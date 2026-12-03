// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

func init() {
	resources = append(resources, func() resource.Resource { return &vmResource{base: needing("vms.cloudinit")} })
}

var (
	vmNameRE   = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,61}[A-Za-z0-9])?$`)
	vmTagRE    = regexp.MustCompile(`^[a-z0-9_][a-z0-9_.+-]{0,63}$`)
	vmMACRE    = regexp.MustCompile(`^[0-9A-F]{2}(:[0-9A-F]{2}){5}$`)
	vmNoEndsRE = regexp.MustCompile(`(?s)^$|^.*[^\n]$`)
)

// vmTimeout bounds a create, an update and a delete of a VM (each waits for EVI's tasks).
const vmTimeout = 30 * time.Minute

// vmResource is a VM: made from a disk image with cloud-init, from an ISO image or as a clone of a template, then kept
// as its configuration says.
type vmResource struct{ base }

var (
	_ resource.ResourceWithImportState    = &vmResource{}
	_ resource.ResourceWithValidateConfig = &vmResource{}
	_ resource.ResourceWithModifyPlan     = &vmResource{}
)

func (r *vmResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_vm"
}

// opt* are a VM's own optional and computed attributes: unchanged, they keep the state's value (null included).
func optStr(desc string) schema.StringAttribute {
	return schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: desc,
		PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}}
}

func optInt(desc string, v ...validator.Int64) schema.Int64Attribute {
	return schema.Int64Attribute{Optional: true, Computed: true, MarkdownDescription: desc, Validators: v,
		PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}}
}

func optBool(desc string) schema.BoolAttribute {
	return schema.BoolAttribute{Optional: true, Computed: true, MarkdownDescription: desc,
		PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()}}
}

// elem* are those of a disk's or an adapter's: an element new in its list stays unknown (not planned null).
func elemStr(desc string) schema.StringAttribute {
	return schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: desc,
		PlanModifiers: []planmodifier.String{keepString{}}}
}

func elemBool(desc string) schema.BoolAttribute {
	return schema.BoolAttribute{Optional: true, Computed: true, MarkdownDescription: desc,
		PlanModifiers: []planmodifier.Bool{keepBool{}}}
}

// sourceKept: the source replaces the VM when it changes — not when the state has none (an imported VM: the source
// is recorded).
func sourceKept(_ context.Context, req planmodifier.ObjectRequest, resp *objectplanmodifier.RequiresReplaceIfFuncResponse) {
	resp.RequiresReplace = !req.StateValue.IsNull() && !req.StateValue.Equal(req.PlanValue)
}

func (r *vmResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	reqStr := func(desc string) schema.StringAttribute {
		return schema.StringAttribute{Required: true, MarkdownDescription: desc}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A VM: made from a disk image with cloud-init, from an ISO image or as a clone of a " +
			"template, then kept as the configuration says — options, processors and memory, disks, adapters, " +
			"cloud-init, pool, folder, running or not. Each change of its configuration carries the ETag read: a VM " +
			"changed in the console since the plan is not overwritten. Destroying it stops it and deletes it with its " +
			"disks.",
		Attributes: map[string]schema.Attribute{
			"id":      schema.StringAttribute{Computed: true, PlanModifiers: keepID, MarkdownDescription: "`c1/101`."},
			"cluster": schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "The cluster: `c1`."},
			"vmid": schema.Int64Attribute{Optional: true, Computed: true, MarkdownDescription: "Its number; left out — " +
				"the cluster's next.", Validators: []validator.Int64{int64validator.Between(100, 999999999)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace(),
					int64planmodifier.UseStateForUnknown()}},
			"node": optStr("The node it is made on (a clone: its template's when left out). DRS may move it later " +
				"(`current_node`); a change here migrates it."),
			"current_node": schema.StringAttribute{Computed: true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
				MarkdownDescription: "The node it is on now."},
			"name": schema.StringAttribute{Required: true, MarkdownDescription: "A DNS name: Latin letters, digits, " +
				"`-` and `.`.", Validators: []validator.String{stringvalidator.RegexMatches(vmNameRE,
				"must be a DNS name: Latin letters, digits, - and . (up to 63)")}},
			"description": schema.StringAttribute{Optional: true, MarkdownDescription: "Its notes (up to 8000 " +
				"characters; not ending with a line break — `chomp()` a heredoc).",
				Validators: []validator.String{stringvalidator.LengthAtMost(8000), stringvalidator.LengthAtLeast(1),
					stringvalidator.RegexMatches(vmNoEndsRE, "must not end with a line break: chomp() it")}},
			"tags": schema.SetAttribute{ElementType: types.StringType, Optional: true,
				MarkdownDescription: "Its tags, lower case (its folder's tag is `folder_id`).",
				Validators: []validator.Set{setvalidator.SizeAtLeast(1), setvalidator.ValueStringsAre(
					stringvalidator.RegexMatches(vmTagRE, "must be lower case: letters, digits, _ . + -"))}},
			"pool": schema.StringAttribute{Optional: true, MarkdownDescription: "Its resource pool (`prod/web`); " +
				"left out — in none."},
			"folder_id": schema.Int64Attribute{Optional: true, MarkdownDescription: "Its folder (`tulpar_folder`); " +
				"left out — in none."},
			"onboot":     optBool("Started with its node."),
			"protection": optBool("Protected from deletion (destroying it fails while on)."),
			"agent":      optBool("The guest agent is on."),
			"ostype":     optStr("EVI's OS type: `l26`, `win11` …"),
			"cpu":        optStr("The processor's type: `x86-64-v2-AES`, `host` …"),
			"cores":      optInt("Cores per socket.", int64validator.Between(1, 512)),
			"sockets":    optInt("Sockets.", int64validator.Between(1, 16)),
			"memory":     optInt("Memory, MiB.", int64validator.AtLeast(16)),
			"balloon":    optInt("The balloon's minimum, MiB (0 — off).", int64validator.AtLeast(0)),
			"source": schema.SingleNestedAttribute{Required: true,
				MarkdownDescription: "What it is made from — one of `image`, `iso`, `clone`. A change makes it again.",
				PlanModifiers: []planmodifier.Object{objectplanmodifier.RequiresReplaceIf(sourceKept,
					"the source replaces the VM", "the source replaces the VM")},
				Attributes: map[string]schema.Attribute{
					"image": schema.SingleNestedAttribute{Optional: true,
						MarkdownDescription: "A disk image with cloud-init imported as `scsi0` (`tulpar_storage_file` of " +
							"content `import`), and a cloud-init drive.",
						Attributes: map[string]schema.Attribute{
							"volid":   reqStr("`local:import/noble-server-cloudimg-amd64.qcow2`."),
							"storage": reqStr("Where its disks go.")}},
					"iso": schema.SingleNestedAttribute{Optional: true,
						MarkdownDescription: "An empty disk and an installation ISO in the drive.",
						Attributes: map[string]schema.Attribute{
							"volid": schema.StringAttribute{Optional: true,
								MarkdownDescription: "`local:iso/debian-13.iso`; left out — an empty drive."},
							"storage": reqStr("Where its disk goes."),
							"size_gib": schema.Int64Attribute{Optional: true,
								MarkdownDescription: "The first disk, GiB (32 when left out; `disk` may grow it)."}}},
					"clone": schema.SingleNestedAttribute{Optional: true,
						MarkdownDescription: "A clone of a template (or of a VM).",
						Attributes: map[string]schema.Attribute{
							"vmid": schema.Int64Attribute{Required: true, MarkdownDescription: "The template."},
							"full": schema.BoolAttribute{Optional: true, MarkdownDescription: "A full copy (a template's " +
								"clone is linked otherwise)."},
							"storage": schema.StringAttribute{Optional: true,
								MarkdownDescription: "Where a full clone's disks go."}}},
				}},
			"disk": schema.ListNestedAttribute{Optional: true, Computed: true,
				PlanModifiers: []planmodifier.List{listplanmodifier.UseStateForUnknown()},
				MarkdownDescription: "All its disks: one grows, moves to another storage, is added; one left out of " +
					"the list is detached and destroyed. A disk does not shrink (the plan says so). A bus's disks are " +
					"numbered in a row. The list left out — the disks are not managed.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"interface": schema.StringAttribute{Required: true, MarkdownDescription: "`scsi0`, `virtio1`, `sata0`.",
						Validators: []validator.String{stringvalidator.RegexMatches(diskKeyRE,
							"must be scsiN, virtioN or sataN")}},
					"storage": elemStr("Its storage (a new disk: the source's when left out)."),
					"size_gib": schema.Int64Attribute{Required: true, MarkdownDescription: "Its size, GiB.",
						Validators: []validator.Int64{int64validator.Between(1, 65536)}},
				}}},
			"network": schema.ListNestedAttribute{Optional: true, Computed: true,
				PlanModifiers: []planmodifier.List{listplanmodifier.UseStateForUnknown()},
				MarkdownDescription: "Its adapters in order: `network[i]` is `netI`; one past the list's end is " +
					"removed. A VM made from an image or an ISO is made with the first. The list left out — the " +
					"adapters are not managed.",
				Validators: []validator.List{listvalidator.SizeAtLeast(1)},
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"bridge": schema.StringAttribute{Required: true, MarkdownDescription: "A bridge or a VNet."},
					"vlan": schema.Int64Attribute{Optional: true, MarkdownDescription: "Its VLAN tag on the bridge.", Validators: []validator.Int64{
						int64validator.Between(1, 4094)}},
					"model":     elemStr("`virtio` (default), `e1000`, `vmxnet3`, `rtl8139`."),
					"mac":       elemStr("Its MAC, upper case; left out — EVI's."),
					"firewall":  elemBool("The VM's firewall on this adapter."),
					"mtu":       schema.Int64Attribute{Optional: true, MarkdownDescription: "Its MTU (576–65520); left out — the bridge's.", Validators: []validator.Int64{int64validator.Between(576, 65520)}},
					"rate":      schema.Float64Attribute{Optional: true, MarkdownDescription: "A rate limit, MB/s."},
					"link_down": elemBool("The link is down."),
				}}},
			"cloud_init": schema.SingleNestedAttribute{Optional: true,
				MarkdownDescription: "Cloud-init (takes effect at the next start). The password is written only: " +
					"Terraform keeps what it wrote in the state (sensitive).",
				Attributes: map[string]schema.Attribute{
					"user": schema.StringAttribute{Optional: true, MarkdownDescription: "The user cloud-init makes."},
					"ssh_keys": schema.ListAttribute{ElementType: types.StringType, Optional: true, MarkdownDescription: "Its SSH public keys.",
						Validators: []validator.List{listvalidator.SizeAtLeast(1)}},
					"password": schema.StringAttribute{Optional: true, Sensitive: true, MarkdownDescription: "Its password (written only)."},
					"ip": schema.ListNestedAttribute{Optional: true, MarkdownDescription: "`ip[i]` is the address of " +
						"`netI`.", NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
						"address": schema.StringAttribute{Optional: true, MarkdownDescription: "`dhcp` or " +
							"`10.0.0.5/24`; left out — none."},
						"gateway": schema.StringAttribute{Optional: true, MarkdownDescription: "The gateway of a static address."}}}},
					"nameserver": schema.ListAttribute{ElementType: types.StringType, Optional: true, MarkdownDescription: "DNS servers.",
						Validators: []validator.List{listvalidator.SizeAtLeast(1)}},
					"searchdomain": schema.ListAttribute{ElementType: types.StringType, Optional: true, MarkdownDescription: "DNS search domains.",
						Validators: []validator.List{listvalidator.SizeAtLeast(1)}},
				}},
			"started": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(true),
				MarkdownDescription: "Running (default) or stopped (shut down; stopped hard when it does not)."},
		},
	}
}

func (r *vmResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m vmModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var src sourceModel
	if as(ctx, m.Source, &src, &resp.Diagnostics) {
		n := 0
		for _, o := range []types.Object{src.Clone, src.Image, src.ISO} {
			if !o.IsNull() {
				n++
			}
		}
		if n != 1 && !src.Clone.IsUnknown() && !src.Image.IsUnknown() && !src.ISO.IsUnknown() {
			resp.Diagnostics.AddAttributeError(path.Root("source"), "One source",
				"Give one of image, iso and clone.")
		}
		if src.Clone.IsNull() && !m.Network.IsUnknown() && m.Network.IsNull() {
			resp.Diagnostics.AddAttributeError(path.Root("network"), "The first adapter",
				"A VM made from an image or an ISO is made with its first adapter: give network.")
		}
		if src.Clone.IsNull() && m.Node.IsNull() {
			resp.Diagnostics.AddAttributeError(path.Root("node"), "Its node",
				"A VM made from an image or an ISO needs the node it is made on.")
		}
	}
	var disks []diskModel
	if !m.Disk.IsNull() && !m.Disk.IsUnknown() && !m.Disk.ElementsAs(ctx, &disks, false).HasError() {
		var iso isoModel
		if as(ctx, src.ISO, &iso, &resp.Diagnostics) && known(iso.SizeGiB) {
			for _, d := range disks {
				if d.Interface.ValueString() == "scsi0" && known(d.SizeGiB) && d.SizeGiB.ValueInt64() != iso.SizeGiB.ValueInt64() {
					resp.Diagnostics.AddAttributeError(path.Root("source").AtName("iso").AtName("size_gib"),
						"The first disk's size twice", "disk's scsi0 says the first disk's size: leave size_gib out.")
				}
			}
		}
		seen := map[string]bool{}
		for i, d := range disks {
			if k := d.Interface.ValueString(); !d.Interface.IsUnknown() && seen[k] {
				resp.Diagnostics.AddAttributeError(path.Root("disk").AtListIndex(i).AtName("interface"),
					"Twice", k+" is given twice.")
			} else {
				seen[k] = true
			}
		}
	}
	var nets []netModel
	if !m.Network.IsNull() && !m.Network.IsUnknown() && !m.Network.ElementsAs(ctx, &nets, false).HasError() {
		for i, n := range nets {
			if !n.MAC.IsNull() && !n.MAC.IsUnknown() && !vmMACRE.MatchString(n.MAC.ValueString()) {
				resp.Diagnostics.AddAttributeError(path.Root("network").AtListIndex(i).AtName("mac"),
					"A MAC in upper case", "EVI keeps MACs in upper case: BC:24:11:AA:BB:CC.")
			}
		}
	}
}

// ModifyPlan: the capability at plan; a disk does not shrink (the plan says so, not the apply); a migration (another
// node) leaves current_node unknown.
func (r *vmResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	r.planNeeds(ctx, req, resp)
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var wasNode, node types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("node"), &wasNode)...)
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("node"), &node)...)
	if !node.IsUnknown() && !node.Equal(wasNode) {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("current_node"), types.StringUnknown())...)
	}
	var was, want types.List
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("disk"), &was)...)
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("disk"), &want)...)
	if was.IsNull() || want.IsNull() || want.IsUnknown() {
		return
	}
	var a, b []diskModel
	resp.Diagnostics.Append(was.ElementsAs(ctx, &a, false)...)
	if want.ElementsAs(ctx, &b, false).HasError() {
		return
	}
	if s := shrinks(a, b); len(s) > 0 {
		resp.Diagnostics.AddAttributeError(path.Root("disk"), "A disk does not shrink",
			strings.Join(s, "; ")+": a disk only grows — give its size or more (or a new disk).")
	}
}

func (r *vmResource) vmPath(m vmModel) string {
	return fmt.Sprintf("/vms/%s/%d", url.PathEscape(m.Cluster.ValueString()), m.VMID.ValueInt64())
}

// config reads the VM's configuration (nil — no such VM) and its ETag.
func (r *vmResource) config(ctx context.Context, m vmModel) (*vmConfig, string, error) {
	resp, err := r.c.Do(ctx, client.Request{Path: r.vmPath(m) + "/config"})
	if err != nil {
		if client.IsNotFound(err) {
			return nil, "", nil
		}
		return nil, "", err
	}
	var c vmConfig
	if err := resp.JSON(&c); err != nil {
		return nil, "", err
	}
	if c.Config == nil {
		c.Config = map[string]any{}
	}
	return &c, resp.ETag, nil
}

func (r *vmResource) read(ctx context.Context, m *vmModel, was vmModel, p private, diags *diag.Diagnostics) bool {
	c, etag, err := r.config(ctx, *m)
	if err != nil {
		fail(diags, "Cannot read the VM", err)
		return true
	}
	if c == nil {
		return false
	}
	m.ID = types.StringValue(fmt.Sprintf("%s/%d", m.Cluster.ValueString(), m.VMID.ValueInt64()))
	m.fill(ctx, c, was, diags)
	keepETag(ctx, p, etag, diags)
	return true
}

// make creates the VM from its source and gives its number.
func (r *vmResource) make(ctx context.Context, m vmModel, diags *diag.Diagnostics) int64 {
	var src sourceModel
	if !as(ctx, m.Source, &src, diags) {
		diags.AddError("No source", "Give source: image, iso or clone.")
		return 0
	}
	var nets []netModel
	if !m.Network.IsNull() && !m.Network.IsUnknown() {
		diags.Append(m.Network.ElementsAs(ctx, &nets, false)...)
	}
	var (
		resp *client.Response
		err  error
	)
	var cl cloneModel
	if as(ctx, src.Clone, &cl, diags) {
		body := map[string]any{"name": m.Name.ValueString(), "full": cl.Full.ValueBool()}
		if known(m.VMID) {
			body["newid"] = m.VMID.ValueInt64()
		}
		if known(m.Node) {
			body["target"] = m.Node.ValueString()
		}
		if known(m.Pool) {
			body["pool"] = m.Pool.ValueString()
		}
		if known(cl.Storage) {
			body["storage"] = cl.Storage.ValueString()
		}
		if known(m.Description) {
			body["description"] = m.Description.ValueString()
		}
		resp, _, err = r.c.Change(ctx, client.Request{Method: "POST", Path: fmt.Sprintf("/vms/%s/%d/clone",
			url.PathEscape(m.Cluster.ValueString()), cl.VMID.ValueInt64()), Body: body})
	} else {
		if len(nets) == 0 {
			diags.AddError("The first adapter", "A VM made from an image or an ISO needs network[0].")
			return 0
		}
		body := map[string]any{"cluster": m.Cluster.ValueString(), "node": m.Node.ValueString(),
			"name": m.Name.ValueString(), "bridge": nets[0].Bridge.ValueString(), "start": false}
		if known(nets[0].VLAN) {
			body["vlan"] = nets[0].VLAN.ValueInt64()
		}
		var img imageModel
		var iso isoModel
		switch {
		case as(ctx, src.Image, &img, diags):
			body["source"], body["media"], body["storage"] = "import", img.VolID.ValueString(), img.Storage.ValueString()
		case as(ctx, src.ISO, &iso, diags):
			body["source"], body["storage"] = "iso", iso.Storage.ValueString()
			if known(iso.VolID) {
				body["media"] = iso.VolID.ValueString()
			}
			if known(iso.SizeGiB) {
				body["disk_gib"] = iso.SizeGiB.ValueInt64()
			}
			var disks []diskModel
			if known(m.Disk) {
				diags.Append(m.Disk.ElementsAs(ctx, &disks, false)...)
			}
			for _, d := range disks { // the first disk is made as the list says
				if d.Interface.ValueString() == "scsi0" && known(d.SizeGiB) {
					body["disk_gib"] = d.SizeGiB.ValueInt64()
				}
			}
		}
		for k, v := range map[string]types.Int64{"vmid": m.VMID, "cores": m.Cores, "memory": m.Memory} {
			if known(v) {
				body[k] = v.ValueInt64()
			}
		}
		for k, v := range map[string]types.String{"cpu": m.CPU, "ostype": m.OSType, "pool": m.Pool,
			"description": m.Description} {
			if known(v) {
				body[k] = v.ValueString()
			}
		}
		resp, _, err = r.c.Change(ctx, client.Request{Method: "POST", Path: "/vms", Body: body})
	}
	if err != nil {
		fail(diags, "Cannot make the VM", err)
		return 0
	}
	var got struct {
		VMID int64 `json:"vmid"`
	}
	if resp == nil || resp.JSON(&got) != nil || got.VMID == 0 {
		diags.AddError("Cannot make the VM", "the API did not say the new VM's number")
		return 0
	}
	return got.VMID
}

// converge makes the VM what want says, from what it is now: was — the state before (its node; nil — just made);
// etag — the configuration's read at plan (its first change carries it).
func (r *vmResource) converge(ctx context.Context, want vmModel, was *vmModel, etag string, diags *diag.Diagnostics) {
	c, _, err := r.config(ctx, want)
	if err != nil || c == nil {
		fail(diags, "Cannot read the VM", fmt.Errorf("%v", orGone(err)))
		return
	}
	var have vmModel
	have.Cluster, have.VMID, have.Node = want.Cluster, want.VMID, want.Node
	have.fill(ctx, c, want, diags)
	calls := &vmCalls{c: r.c, base: r.vmPath(want), etag: etag}
	step := func(what string, err error) bool {
		if err != nil {
			fail(diags, what, err)
			return false
		}
		return true
	}
	if !step("Cannot change the VM's options", r.options(ctx, calls, want, have, diags)) ||
		!step("Cannot change the VM's processors and memory", r.resources(ctx, calls, want, have)) ||
		!step("Cannot change the VM's cloud-init", r.cloudInit(ctx, calls, want, have, was, c, diags)) {
		return
	}
	if known(want.Disk) {
		var hd, wd []diskModel
		diags.Append(have.Disk.ElementsAs(ctx, &hd, false)...)
		diags.Append(want.Disk.ElementsAs(ctx, &wd, false)...)
		read := func() (map[string]any, error) {
			c, _, err := r.config(ctx, want)
			if err != nil || c == nil {
				return nil, orGone(err)
			}
			return c.Config, nil
		}
		if !step("Cannot change the VM's disks", calls.disks(ctx, hd, wd, r.storageOf(ctx, want, hd, diags), read)) {
			return
		}
	}
	if known(want.Network) {
		var hn, wn []netModel
		diags.Append(have.Network.ElementsAs(ctx, &hn, false)...)
		diags.Append(want.Network.ElementsAs(ctx, &wn, false)...)
		if !step("Cannot change the VM's adapters", calls.networks(ctx, netKeys(c.Config), hn, wn)) {
			return
		}
	}
	guest := fmt.Sprintf("%s/%d", want.Cluster.ValueString(), want.VMID.ValueInt64())
	if !want.Pool.Equal(have.Pool) && !want.Pool.IsUnknown() {
		to := "-"
		if !want.Pool.IsNull() {
			to = want.Pool.ValueString()
		}
		if !step("Cannot move the VM to its pool", calls.other(ctx, "POST", "/pools/"+
			url.PathEscape(want.Cluster.ValueString())+"/"+url.PathEscape(strings.ReplaceAll(to, "/", "~"))+
			"/members", map[string]any{"vmids": []int64{want.VMID.ValueInt64()}})) {
			return
		}
	}
	if !want.FolderID.Equal(have.FolderID) && !want.FolderID.IsUnknown() {
		to := "-"
		if !want.FolderID.IsNull() {
			to = strconv.FormatInt(want.FolderID.ValueInt64(), 10)
		}
		if !step("Cannot move the VM to its folder", calls.other(ctx, "POST", "/folders/"+to+"/members",
			map[string]any{"guests": []string{guest}})) {
			return
		}
	}
	if was != nil && known(want.Node) && known(was.Node) && want.Node.ValueString() != was.Node.ValueString() &&
		want.Node.ValueString() != have.CurrentNode.ValueString() {
		if !step("Cannot migrate the VM", calls.other(ctx, "POST", r.vmPath(want)+"/migrate",
			map[string]any{"target": want.Node.ValueString()})) {
			return
		}
	}
	if known(want.Started) && want.Started.ValueBool() != have.Started.ValueBool() {
		if want.Started.ValueBool() {
			step("Cannot start the VM", calls.other(ctx, "POST", r.vmPath(want)+"/power/start", map[string]any{}))
		} else if err := calls.other(ctx, "POST", r.vmPath(want)+"/power/shutdown", map[string]any{}); err != nil {
			step("Cannot stop the VM", calls.other(ctx, "POST", r.vmPath(want)+"/power/stop", map[string]any{}))
		}
	}
}

func orGone(err error) error {
	if err == nil {
		return fmt.Errorf("the VM is gone")
	}
	return err
}

func known(v interface {
	IsNull() bool
	IsUnknown() bool
}) bool {
	return !v.IsNull() && !v.IsUnknown()
}

// storageOf is where a new disk goes when it does not say: the source's storage, else the first disk's.
func (r *vmResource) storageOf(ctx context.Context, m vmModel, have []diskModel, diags *diag.Diagnostics) string {
	var src sourceModel
	if as(ctx, m.Source, &src, diags) {
		var img imageModel
		var iso isoModel
		var cl cloneModel
		switch {
		case as(ctx, src.Image, &img, diags):
			return img.Storage.ValueString()
		case as(ctx, src.ISO, &iso, diags):
			return iso.Storage.ValueString()
		case as(ctx, src.Clone, &cl, diags) && known(cl.Storage):
			return cl.Storage.ValueString()
		}
	}
	if len(have) > 0 {
		return have[0].Storage.ValueString()
	}
	return ""
}

func (r *vmResource) options(ctx context.Context, calls *vmCalls, want, have vmModel, diags *diag.Diagnostics) error {
	body := map[string]any{}
	if want.Name.ValueString() != have.Name.ValueString() {
		body["name"] = want.Name.ValueString()
	}
	if !want.Description.IsUnknown() && want.Description.ValueString() != have.Description.ValueString() {
		body["description"] = want.Description.ValueString()
	}
	if !want.Tags.IsUnknown() {
		w, h := stringsOf(ctx, want.Tags, diags), stringsOf(ctx, have.Tags, diags)
		slices.Sort(w)
		slices.Sort(h)
		if !slices.Equal(w, h) {
			body["tags"] = append([]string{}, w...)
		}
	}
	for k, pair := range map[string][2]types.Bool{"onboot": {want.OnBoot, have.OnBoot},
		"protection": {want.Protection, have.Protection}, "agent": {want.Agent, have.Agent}} {
		if known(pair[0]) && pair[0].ValueBool() != pair[1].ValueBool() {
			body[k] = pair[0].ValueBool()
		}
	}
	if known(want.OSType) && want.OSType.ValueString() != have.OSType.ValueString() {
		body["ostype"] = want.OSType.ValueString()
	}
	if len(body) == 0 {
		return nil
	}
	_, err := calls.config(ctx, "PATCH", "/config/options", body)
	return err
}

func (r *vmResource) resources(ctx context.Context, calls *vmCalls, want, have vmModel) error {
	body := map[string]any{}
	for k, pair := range map[string][2]types.Int64{"cores": {want.Cores, have.Cores},
		"sockets": {want.Sockets, have.Sockets}, "memory": {want.Memory, have.Memory},
		"balloon": {want.Balloon, have.Balloon}} {
		if known(pair[0]) && (pair[1].IsNull() || pair[0].ValueInt64() != pair[1].ValueInt64()) {
			body[k] = pair[0].ValueInt64()
		}
	}
	if known(want.CPU) && want.CPU.ValueString() != have.CPU.ValueString() {
		body["cpu"] = want.CPU.ValueString()
	}
	if len(body) == 0 {
		return nil
	}
	_, err := calls.config(ctx, "PATCH", "/config/resources", body)
	return err
}

// cloudInit writes what differs of the wanted cloud-init (the password when it differs from the state's, which keeps
// what was written); a VM without a cloud-init drive gets one on the source's storage.
func (r *vmResource) cloudInit(ctx context.Context, calls *vmCalls, want, have vmModel, was *vmModel, c *vmConfig,
	diags *diag.Diagnostics) error {
	var w ciModel
	if !as(ctx, want.CloudInit, &w, diags) || c.CloudInit == nil {
		return nil
	}
	h := cloudInitOf(ctx, c, vmModel{CloudInit: types.ObjectNull(ciTypes)}, diags)
	var old ciModel
	if was != nil {
		as(ctx, was.CloudInit, &old, diags)
	}
	body := map[string]any{}
	str := func(v types.String) any {
		if v.IsNull() {
			return nil
		}
		return v.ValueString()
	}
	if !w.User.Equal(h.User) {
		body["user"] = str(w.User)
	}
	joined := func(l types.List, sep string) any {
		if l.IsNull() {
			return nil
		}
		return strings.Join(stringsOfList(ctx, l, diags), sep)
	}
	if !w.SSHKeys.Equal(h.SSHKeys) {
		body["ssh_keys"] = joined(w.SSHKeys, "\n")
	}
	if !w.Nameserver.Equal(h.Nameserver) {
		body["nameserver"] = joined(w.Nameserver, " ")
	}
	if !w.Searchdomain.Equal(h.Searchdomain) {
		body["searchdomain"] = joined(w.Searchdomain, " ")
	}
	if !w.IP.Equal(h.IP) {
		var ips []ciIPModel
		if !w.IP.IsNull() {
			diags.Append(w.IP.ElementsAs(ctx, &ips, false)...)
		}
		list := []any{}
		for _, ip := range ips {
			if ip.Address.IsNull() {
				list = append(list, nil)
				continue
			}
			e := map[string]any{"address": ip.Address.ValueString()}
			if !ip.Gateway.IsNull() {
				e["gateway"] = ip.Gateway.ValueString()
			}
			list = append(list, e)
		}
		body["ip"] = list
	}
	if !w.Password.Equal(old.Password) || (w.Password.IsNull() != !c.CloudInit.PasswordSet) {
		body["password"] = str(w.Password)
	}
	if len(body) == 0 {
		return nil
	}
	if !c.CloudInit.Drive {
		body["storage"] = r.storageOf(ctx, want, nil, diags)
	}
	_, err := calls.config(ctx, "PATCH", "/config/cloudinit", body)
	return err
}

func stringsOfList(ctx context.Context, l types.List, diags *diag.Diagnostics) []string {
	var out []string
	if !l.IsNull() && !l.IsUnknown() {
		diags.Append(l.ElementsAs(ctx, &out, false)...)
	}
	return out
}

func (r *vmResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m vmModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, vmTimeout)
	defer cancel()
	vmid := r.make(ctx, m, &resp.Diagnostics)
	if vmid == 0 {
		return
	}
	m.VMID = types.Int64Value(vmid)
	r.converge(ctx, m, nil, "", &resp.Diagnostics)
	got := m // made: in the state even when a later step failed (Terraform then marks it tainted)
	if r.read(ctx, &got, m, resp.Private, &resp.Diagnostics) {
		got.Source = m.Source
		resp.Diagnostics.Append(resp.State.Set(ctx, got)...)
	}
}

func (r *vmResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m vmModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	was := m
	if !r.read(ctx, &m, was, resp.Private, &resp.Diagnostics) {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *vmResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, was vmModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &was)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, vmTimeout)
	defer cancel()
	r.converge(ctx, m, &was, etagOf(ctx, req.Private), &resp.Diagnostics)
	got := m
	if r.read(ctx, &got, m, resp.Private, &resp.Diagnostics) {
		got.Source = m.Source
		resp.Diagnostics.Append(resp.State.Set(ctx, got)...)
	}
}

func (r *vmResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m vmModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, vmTimeout)
	defer cancel()
	c, _, err := r.config(ctx, m)
	if err != nil {
		fail(&resp.Diagnostics, "Cannot read the VM", err)
		return
	}
	if c == nil {
		return
	}
	if c.Guest.Status == "running" {
		if _, _, err := r.c.Change(ctx, client.Request{Method: "POST", Path: r.vmPath(m) + "/power/stop",
			Body: map[string]any{}}); err != nil {
			fail(&resp.Diagnostics, "Cannot stop the VM", err)
			return
		}
	}
	_, _, err = r.c.Change(ctx, client.Request{Method: "DELETE", Path: r.vmPath(m),
		Query: url.Values{"confirm": {c.str("name")}}})
	if err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Cannot delete the VM", err)
	}
}

func (r *vmResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	cluster, num, err := split2(req.ID, "«cluster/vmid»")
	var vmid int64
	if err == nil {
		vmid, err = strconv.ParseInt(num, 10, 64)
	}
	if err != nil || vmid < 100 {
		resp.Diagnostics.AddError("Bad import id", "«cluster/vmid» is expected")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("cluster"), cluster)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("vmid"), vmid)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
