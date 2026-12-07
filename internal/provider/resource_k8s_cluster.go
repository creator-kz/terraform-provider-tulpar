// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"net/url"
	"strconv"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

func init() {
	resources = append(resources, func() resource.Resource { return &k8sClusterResource{base: needing("k8s")} })
}

// k8sTimeout is how long a change of the cluster (a platform job: VMs made, Kubernetes deployed) may take.
const k8sTimeout = 120 * time.Minute

const k8sNeeds = " Needs Tulpar 1.34.0+ and the licence's function «k8s»."

// k8sClusterResource is the Kubernetes cluster of the site's DevOps kit (one a site): its parameters in the seed,
// applied by the component's platform job.
type k8sClusterResource struct{ base }

var _ resource.ResourceWithImportState = &k8sClusterResource{}

type k8sClusterModel struct {
	ID            types.String `tfsdk:"id"`
	ControlPlanes types.Int64  `tfsdk:"control_planes"`
	Workers       types.Int64  `tfsdk:"workers"`
	CPSize        types.Object `tfsdk:"cp_size"`
	WorkerSize    types.Object `tfsdk:"worker_size"`
	CiliumTunnel  types.String `tfsdk:"cilium_tunnel"`
	Gitlab        types.Bool   `tfsdk:"gitlab"`
	Harbor        types.Bool   `tfsdk:"harbor"`
	DestroyMode   types.String `tfsdk:"destroy_mode"`
	State         types.String `tfsdk:"state"`
	Hypervisors   types.Int64  `tfsdk:"hypervisors"`
	VMs           types.List   `tfsdk:"vms"`
}

type k8sSizeModel struct {
	Cores    types.Int64 `tfsdk:"cores"`
	MemoryMB types.Int64 `tfsdk:"memory_mb"`
	DiskGB   types.Int64 `tfsdk:"disk_gb"`
}

var k8sSizeTypes = map[string]attr.Type{"cores": types.Int64Type, "memory_mb": types.Int64Type,
	"disk_gb": types.Int64Type}

type k8sVMModel struct {
	Name     types.String `tfsdk:"name"`
	Role     types.String `tfsdk:"role"`
	VMID     types.Int64  `tfsdk:"vmid"`
	IP       types.String `tfsdk:"ip"`
	Node     types.String `tfsdk:"node"`
	Cores    types.Int64  `tfsdk:"cores"`
	MemoryMB types.Int64  `tfsdk:"memory_mb"`
	DiskGB   types.Int64  `tfsdk:"disk_gb"`
}

var k8sVMTypes = map[string]attr.Type{"name": types.StringType, "role": types.StringType, "vmid": types.Int64Type,
	"ip": types.StringType, "node": types.StringType, "cores": types.Int64Type, "memory_mb": types.Int64Type,
	"disk_gb": types.Int64Type}

func (r *k8sClusterResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_k8s_cluster"
}

func k8sSize(desc string, diskMax int64) schema.SingleNestedAttribute {
	elem := func(desc string, lo, hi int64) schema.Int64Attribute {
		return schema.Int64Attribute{Optional: true, Computed: true, MarkdownDescription: desc,
			Validators: []validator.Int64{int64validator.Between(lo, hi)}, PlanModifiers: []planmodifier.Int64{keepInt64{}}}
	}
	return schema.SingleNestedAttribute{Optional: true, Computed: true, MarkdownDescription: desc,
		PlanModifiers: []planmodifier.Object{objectplanmodifier.UseStateForUnknown()},
		Attributes: map[string]schema.Attribute{
			"cores":     elem("vCPUs (1–512).", 1, 512),
			"memory_mb": elem("Memory, MiB (1024–2097152).", 1024, 2097152),
			"disk_gb":   elem("The disk, GB (20–"+strconv.FormatInt(diskMax, 10)+").", 20, diskMax),
		}}
}

func (r *k8sClusterResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	vm := func(desc string, t attr.Type) schema.Attribute {
		if t == types.Int64Type {
			return schema.Int64Attribute{Computed: true, MarkdownDescription: desc}
		}
		return schema.StringAttribute{Computed: true, MarkdownDescription: desc}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "The Kubernetes cluster of the site's DevOps kit — one a site: VMs of its control planes " +
			"and workers on the hypervisors of the controller's cluster, Cilium, and GitLab and Harbor when asked. " +
			"Its parameters are kept in the site's seed and applied by the component's platform job (up to 120 " +
			"minutes); what the configuration leaves out stays as it acts now (a new cluster — the defaults). Each " +
			"change carries the ETag read. A cluster the site has deployed already is imported, not made again. " +
			"Destroying the resource takes Kubernetes down (`destroy_mode`)." + k8sNeeds,
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: keepID, MarkdownDescription: "`cluster`."},
			"control_planes": optInt("Control planes: 1, 3, 5 or 7 (an odd number — etcd's quorum), each on a "+
				"hypervisor of its own; never fewer than the cluster has (etcd does not shrink).",
				int64validator.OneOf(1, 3, 5, 7)),
			"workers":     optInt("Workers, 1–32, each on a hypervisor of its own.", int64validator.Between(1, 32)),
			"cp_size":     k8sSize("A control plane's VM.", 4096),
			"worker_size": k8sSize("A worker's VM.", 65536),
			"cilium_tunnel": schema.StringAttribute{Optional: true, Computed: true,
				MarkdownDescription: "Cilium's tunnel between the hypervisors: `geneve` or `vxlan`.",
				Validators:          []validator.String{stringvalidator.OneOf("geneve", "vxlan")},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"gitlab": optBool("Deploy GitLab in the cluster (the site's default: `true`; its other settings — the " +
				"seed's)."),
			"harbor": optBool("Deploy Harbor in the cluster (the site's default: `true`; its other settings — the " +
				"seed's)."),
			"destroy_mode": schema.StringAttribute{Optional: true,
				MarkdownDescription: "What destroying the resource does: `disable` (not given) takes Kubernetes " +
					"down and keeps its VMs, `purge` deletes the VMs and their data too.",
				Validators: []validator.String{stringvalidator.OneOf("disable", "purge")}},
			"state": schema.StringAttribute{Computed: true,
				MarkdownDescription: "The component's state: `enabled`, `failed`, …"},
			"hypervisors": schema.Int64Attribute{Computed: true,
				MarkdownDescription: "The hypervisors the cluster's VMs are placed on."},
			"vms": schema.ListNestedAttribute{Computed: true, MarkdownDescription: "The cluster's VMs.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"name": vm("Its name.", types.StringType), "role": vm("`control-plane` or `worker`.", types.StringType),
					"vmid": vm("Its VMID.", types.Int64Type), "ip": vm("Its address.", types.StringType),
					"node": vm("Its hypervisor.", types.StringType), "cores": vm("vCPUs.", types.Int64Type),
					"memory_mb": vm("Memory, MiB.", types.Int64Type), "disk_gb": vm("The disk, GB.", types.Int64Type),
				}}},
		},
	}
}

// k8sClusterView is what GET /k8s/cluster answers.
type k8sClusterView struct {
	State  string `json:"state"`
	Params struct {
		ControlPlanes int64          `json:"control_planes"`
		Workers       int64          `json:"workers"`
		CPSize        map[string]any `json:"cp_size"`
		WorkerSize    map[string]any `json:"worker_size"`
		CiliumTunnel  string         `json:"cilium_tunnel"`
		Gitlab        map[string]any `json:"gitlab"`
		Harbor        map[string]any `json:"harbor"`
	} `json:"params"`
	Hypervisors int64            `json:"hypervisors"`
	VMs         []map[string]any `json:"vms"`
	etag        string
}

func (r *k8sClusterResource) get(ctx context.Context) (*k8sClusterView, error) {
	resp, err := r.c.Do(ctx, client.Request{Path: "/k8s/cluster"})
	if err != nil {
		return nil, err
	}
	var v k8sClusterView
	if err := resp.JSON(&v); err != nil {
		return nil, err
	}
	v.etag = resp.ETag
	return &v, nil
}

func k8sSizeOf(ctx context.Context, m map[string]any, diags *diag.Diagnostics) types.Object {
	return objectOf(ctx, k8sSizeTypes, k8sSizeModel{Cores: asInt64(m["cores"]), MemoryMB: asInt64(m["memory_mb"]),
		DiskGB: asInt64(m["disk_gb"])}, diags)
}

// fill puts the API's view into the model (the ETag into private); false — the cluster is not deployed.
func (r *k8sClusterResource) fill(ctx context.Context, v *k8sClusterView, m *k8sClusterModel, p private,
	diags *diag.Diagnostics) bool {
	if v.State == "disabled" || v.State == "" {
		return false
	}
	m.ID = types.StringValue("cluster")
	m.ControlPlanes, m.Workers = types.Int64Value(v.Params.ControlPlanes), types.Int64Value(v.Params.Workers)
	m.CPSize, m.WorkerSize = k8sSizeOf(ctx, v.Params.CPSize, diags), k8sSizeOf(ctx, v.Params.WorkerSize, diags)
	m.CiliumTunnel = types.StringValue(v.Params.CiliumTunnel)
	m.Gitlab, m.Harbor = types.BoolValue(truthy(v.Params.Gitlab["enabled"])), types.BoolValue(truthy(v.Params.Harbor["enabled"]))
	m.State, m.Hypervisors = types.StringValue(v.State), types.Int64Value(v.Hypervisors)
	vms := make([]k8sVMModel, 0, len(v.VMs))
	for _, x := range v.VMs {
		vms = append(vms, k8sVMModel{Name: types.StringValue(asString(x["name"])),
			Role: types.StringValue(asString(x["role"])), VMID: asInt64(x["vmid"]), IP: strOrNull(asString(x["ip"])),
			Node: strOrNull(asString(x["node"])), Cores: asInt64(x["cores"]), MemoryMB: asInt64(x["memory_mb"]),
			DiskGB: asInt64(x["disk_gb"])})
	}
	m.VMs = listOfObjects(ctx, k8sVMTypes, vms, diags)
	keepETag(ctx, p, v.etag, diags)
	return true
}

// body: the parameters known in the plan, as `PUT /k8s/cluster` takes them (those left out — the defaults).
func (m k8sClusterModel) body(ctx context.Context, diags *diag.Diagnostics) map[string]any {
	out := map[string]any{}
	for k, v := range map[string]types.Int64{"control_planes": m.ControlPlanes, "workers": m.Workers} {
		if known(v) {
			out[k] = v.ValueInt64()
		}
	}
	for k, o := range map[string]types.Object{"cp_size": m.CPSize, "worker_size": m.WorkerSize} {
		var s k8sSizeModel
		if known(o) && as(ctx, o, &s, diags) {
			size := map[string]any{}
			for f, v := range map[string]types.Int64{"cores": s.Cores, "memory_mb": s.MemoryMB, "disk_gb": s.DiskGB} {
				if known(v) {
					size[f] = v.ValueInt64()
				}
			}
			out[k] = size
		}
	}
	if known(m.CiliumTunnel) {
		out["cilium_tunnel"] = m.CiliumTunnel.ValueString()
	}
	for k, v := range map[string]types.Bool{"gitlab": m.Gitlab, "harbor": m.Harbor} {
		if known(v) {
			out[k] = map[string]any{"enabled": v.ValueBool()}
		}
	}
	return out
}

// apply sends the parameters and waits for the component's job; then reads the cluster into the model.
func (r *k8sClusterResource) apply(ctx context.Context, m *k8sClusterModel, etag string, p private,
	diags *diag.Diagnostics) {
	ctx, cancel := context.WithTimeout(ctx, k8sTimeout)
	defer cancel()
	body := m.body(ctx, diags)
	if diags.HasError() {
		return
	}
	if _, _, err := r.c.Change(ctx, client.Request{Method: "PUT", Path: "/k8s/cluster", Body: body,
		IfMatch: etag}); err != nil {
		fail(diags, "Cannot apply the Kubernetes cluster", err)
		return
	}
	v, err := r.get(ctx)
	if err != nil {
		fail(diags, "Cannot read the Kubernetes cluster", err)
		return
	}
	if !r.fill(ctx, v, m, p, diags) {
		diags.AddError("The Kubernetes cluster is not deployed", "The component's job ended, but the site reads the "+
			"cluster as «"+v.State+"»: see the job in the console's «Jobs».")
	}
}

func (r *k8sClusterResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m k8sClusterModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	v, err := r.get(ctx)
	if err != nil {
		fail(&resp.Diagnostics, "Cannot read the Kubernetes cluster", err)
		return
	}
	if v.State != "disabled" && v.State != "" {
		resp.Diagnostics.AddError("The Kubernetes cluster exists", "The site has deployed its Kubernetes cluster "+
			"already (state «"+v.State+"»): a site has one.\n\nImport it: terraform import <address of this resource> "+
			"cluster")
		return
	}
	r.apply(ctx, &m, v.etag, resp.Private, &resp.Diagnostics)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
	}
}

func (r *k8sClusterResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m k8sClusterModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	v, err := r.get(ctx)
	if err != nil {
		fail(&resp.Diagnostics, "Cannot read the Kubernetes cluster", err)
		return
	}
	if !r.fill(ctx, v, &m, resp.Private, &resp.Diagnostics) {
		resp.State.RemoveResource(ctx) // taken down outside Terraform
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *k8sClusterResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m k8sClusterModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	r.apply(ctx, &m, etagOf(ctx, req.Private), resp.Private, &resp.Diagnostics)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
	}
}

// Delete takes Kubernetes down: `disable` keeps the VMs, `purge` deletes them and their data.
func (r *k8sClusterResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m k8sClusterModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	mode := "disable"
	if known(m.DestroyMode) {
		mode = m.DestroyMode.ValueString()
	}
	ctx, cancel := context.WithTimeout(ctx, k8sTimeout)
	defer cancel()
	_, _, err := r.c.Change(ctx, client.Request{Method: "DELETE", Path: "/k8s/cluster",
		Query: url.Values{"mode": {mode}, "confirm": {"devops"}}})
	if err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Cannot take the Kubernetes cluster down", err)
	}
}

func (r *k8sClusterResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if req.ID != "cluster" {
		resp.Diagnostics.AddError("Bad import id", "the Kubernetes cluster is imported as «cluster»")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), "cluster")...)
}
