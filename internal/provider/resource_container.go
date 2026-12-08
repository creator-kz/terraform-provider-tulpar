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

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

func init() {
	resources = append(resources, func() resource.Resource { return &containerResource{} })
}

// containerResource is a container made from a template, then kept as the configuration says.
type containerResource struct{ base }

var (
	_ resource.ResourceWithImportState = &containerResource{}
	_ resource.ResourceWithModifyPlan  = &containerResource{}
)

type containerModel struct {
	ID          types.String `tfsdk:"id"`
	Cluster     types.String `tfsdk:"cluster"`
	VMID        types.Int64  `tfsdk:"vmid"`
	Node        types.String `tfsdk:"node"`
	CurrentNode types.String `tfsdk:"current_node"`
	Name        types.String `tfsdk:"name"`
	OSTemplate  types.String `tfsdk:"ostemplate"`
	Storage     types.String `tfsdk:"storage"`
	SizeGiB     types.Int64  `tfsdk:"size_gib"`
	Cores       types.Int64  `tfsdk:"cores"`
	Memory      types.Int64  `tfsdk:"memory"`
	Swap        types.Int64  `tfsdk:"swap"`
	Privileged  types.Bool   `tfsdk:"privileged"`
	Password    types.String `tfsdk:"password"`
	SSHKeys     types.List   `tfsdk:"ssh_keys"`
	Network     types.Object `tfsdk:"network"`
	More        types.List   `tfsdk:"more_networks"`
	Mounts      types.List   `tfsdk:"mounts"`
	OnBoot      types.Bool   `tfsdk:"onboot"`
	Protection  types.Bool   `tfsdk:"protection"`
	Tags        types.Set    `tfsdk:"tags"`
	Pool        types.String `tfsdk:"pool"`
	FolderID    types.Int64  `tfsdk:"folder_id"`
	Description types.String `tfsdk:"description"`
	Started     types.Bool   `tfsdk:"started"`
}

type ctNetModel struct {
	Bridge   types.String `tfsdk:"bridge"`
	VLAN     types.Int64  `tfsdk:"vlan"`
	IP       types.String `tfsdk:"ip"`
	GW       types.String `tfsdk:"gw"`
	Firewall types.Bool   `tfsdk:"firewall"`
	MAC      types.String `tfsdk:"mac"`
}

var ctNetTypes = map[string]attr.Type{"bridge": types.StringType, "vlan": types.Int64Type, "ip": types.StringType,
	"gw": types.StringType, "firewall": types.BoolType, "mac": types.StringType}

// ctMountModel is a mount point of a container (1.0.0): mpI of its configuration.
type ctMountModel struct {
	Path    types.String `tfsdk:"path"`
	Storage types.String `tfsdk:"storage"`
	SizeGiB types.Int64  `tfsdk:"size_gib"`
}

var (
	ctMountTypes = map[string]attr.Type{"path": types.StringType, "storage": types.StringType, "size_gib": types.Int64Type}
	ctMountKeyRE = regexp.MustCompile(`^mp(\d+)$`)
	ctMountRE    = regexp.MustCompile(`^/[^\s,=]{0,254}$`)
)

// madeWith: what a container is made from (its template, password, keys) replaces it when it changes — not when the
// state has none (an imported container: recorded in place).
func madeWithString(_ context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
	resp.RequiresReplace = !req.StateValue.IsNull() && !req.StateValue.Equal(req.PlanValue)
}

func madeWithList(_ context.Context, req planmodifier.ListRequest, resp *listplanmodifier.RequiresReplaceIfFuncResponse) {
	resp.RequiresReplace = !req.StateValue.IsNull() && !req.StateValue.Equal(req.PlanValue)
}

func (r *containerResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_container"
}

func (r *containerResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	why := "what the container is made from replaces it"
	resp.Schema = schema.Schema{
		MarkdownDescription: "A container made from a template, then kept as the configuration says — its root " +
			"disk (it grows), processors, memory and swap, its adapters, its mount points, options, pool, folder, the node (a " +
			"change migrates it, a running one restarts) and running or not. Each change of its configuration carries " +
			"the ETag read. Destroying it stops it and deletes it with its disks.",
		Attributes: map[string]schema.Attribute{
			"id":      schema.StringAttribute{Computed: true, PlanModifiers: keepID, MarkdownDescription: "`c1/200`."},
			"cluster": schema.StringAttribute{Required: true, PlanModifiers: replace, MarkdownDescription: "The cluster: `c1`."},
			"vmid": schema.Int64Attribute{Optional: true, Computed: true, MarkdownDescription: "Its number; left out — the next free one.",
				Validators: []validator.Int64{int64validator.Between(100, 999999999)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace(),
					int64planmodifier.UseStateForUnknown()}},
			"node": schema.StringAttribute{Required: true, MarkdownDescription: "The node it is made on; a change " +
				"migrates it (DRS may move it later: `current_node`)."},
			"current_node": schema.StringAttribute{Computed: true, MarkdownDescription: "The node it is on now.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"name": schema.StringAttribute{Required: true, MarkdownDescription: "Its host name (a DNS name).",
				Validators: []validator.String{stringvalidator.RegexMatches(vmNameRE, "must be a DNS name")}},
			"ostemplate": schema.StringAttribute{Required: true, MarkdownDescription: "Its template: " +
				"`local:vztmpl/debian-13-standard_13.1-1_amd64.tar.zst` (`tulpar_storage_file` of content `vztmpl`).",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplaceIf(madeWithString, why, why)}},
			"storage": schema.StringAttribute{Required: true, MarkdownDescription: "Where its root disk goes.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
			"size_gib": schema.Int64Attribute{Optional: true, Computed: true, MarkdownDescription: "Its root disk, " +
				"GiB (8 when left out); it grows, it does not shrink.",
				Validators:    []validator.Int64{int64validator.Between(1, 65536)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}},
			"cores":  optInt("Cores.", int64validator.Between(1, 512)),
			"memory": optInt("Memory, MiB.", int64validator.AtLeast(16)),
			"swap":   optInt("Swap, MiB.", int64validator.AtLeast(0)),
			"privileged": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				MarkdownDescription: "Privileged (root of the node; an administrator of the whole site makes it).",
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.RequiresReplace()}},
			"password": schema.StringAttribute{Optional: true, Sensitive: true,
				MarkdownDescription: "root's password at its making (8 characters or more; or ssh_keys).",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplaceIf(madeWithString, why, why)},
				Validators:          []validator.String{stringvalidator.LengthAtLeast(8)}},
			"ssh_keys": schema.ListAttribute{ElementType: types.StringType, Optional: true,
				MarkdownDescription: "root's SSH keys at its making.",
				Validators:          []validator.List{listvalidator.SizeAtLeast(1)},
				PlanModifiers:       []planmodifier.List{listplanmodifier.RequiresReplaceIf(madeWithList, why, why)}},
			"network": schema.SingleNestedAttribute{Required: true, MarkdownDescription: "Its first adapter (eth0).",
				Attributes: map[string]schema.Attribute{
					"bridge": schema.StringAttribute{Required: true, MarkdownDescription: "A bridge or a VNet."},
					"vlan": schema.Int64Attribute{Optional: true, MarkdownDescription: "Its VLAN tag on the bridge.",
						Validators: []validator.Int64{int64validator.Between(1, 4094)}},
					"ip": schema.StringAttribute{Optional: true, Computed: true,
						MarkdownDescription: "`dhcp` (default; an IPAM segment's address when its bridge is one) or " +
							"`10.0.0.5/24`.",
						PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
					"gw":       schema.StringAttribute{Optional: true, MarkdownDescription: "The gateway (with an address)."},
					"firewall": optBool("The container's firewall on this adapter."),
					"mac":      optStr("Its MAC, upper case; left out — EVI's."),
				}},
			"more_networks": schema.ListNestedAttribute{Optional: true, Computed: true,
				PlanModifiers: []planmodifier.List{listplanmodifier.UseStateForUnknown()},
				MarkdownDescription: "Its adapters after the first, in order: `more_networks[i]` is `net(i+1)` " +
					"(`eth(i+1)` inside); one past the list's end is removed. The list left out — they are not managed.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"bridge": schema.StringAttribute{Required: true, MarkdownDescription: "A bridge or a VNet."},
					"vlan": schema.Int64Attribute{Optional: true, MarkdownDescription: "Its VLAN tag on the bridge.",
						Validators: []validator.Int64{int64validator.Between(1, 4094)}},
					"ip":       elemStr("`dhcp` (default) or `10.0.0.5/24`."),
					"gw":       schema.StringAttribute{Optional: true, MarkdownDescription: "The gateway (with an address)."},
					"firewall": elemBool("The container's firewall on this adapter."),
					"mac":      elemStr("Its MAC, upper case; left out — EVI's."),
				}}},
			"mounts": schema.ListNestedAttribute{Optional: true, Computed: true,
				PlanModifiers: []planmodifier.List{listplanmodifier.UseStateForUnknown()},
				MarkdownDescription: "Its mount points in order: `mounts[i]` is `mpI`. One past the list's end is " +
					"added; a mount point grows and moves to another storage — its path stays, it does not shrink, and " +
					"none is taken away (the API detaches no mount point of a container: it stays while the container " +
					"is). The list left out — they are not managed.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"path": schema.StringAttribute{Required: true, MarkdownDescription: "Where it is mounted: `/data`.",
						Validators: []validator.String{stringvalidator.RegexMatches(ctMountRE,
							"must be an absolute path without spaces, commas and «=»")}},
					"storage": schema.StringAttribute{Required: true, MarkdownDescription: "Its storage; a change moves it."},
					"size_gib": schema.Int64Attribute{Required: true, MarkdownDescription: "Its size, GiB; it grows, " +
						"it does not shrink.", Validators: []validator.Int64{int64validator.Between(1, 65536)}},
				}}},
			"onboot":     optBool("Started with its node."),
			"protection": optBool("Protected from deletion."),
			"tags": schema.SetAttribute{ElementType: types.StringType, Optional: true, MarkdownDescription: "Its tags, lower case.",
				Validators: []validator.Set{setvalidator.SizeAtLeast(1), setvalidator.ValueStringsAre(
					stringvalidator.RegexMatches(vmTagRE, "must be lower case: letters, digits, _ . + -"))}},
			"pool":      schema.StringAttribute{Optional: true, MarkdownDescription: "Its resource pool; left out — none."},
			"folder_id": schema.Int64Attribute{Optional: true, MarkdownDescription: "Its folder; left out — none."},
			"description": schema.StringAttribute{Optional: true, MarkdownDescription: "Its notes (up to 8000 characters).", Validators: []validator.String{
				stringvalidator.LengthAtMost(8000), stringvalidator.LengthAtLeast(1),
				stringvalidator.RegexMatches(vmNoEndsRE, "must not end with a line break: chomp() it")}},
			"started": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(true),
				MarkdownDescription: "Running (default) or stopped."},
		},
	}
}

// ModifyPlan: the root disk does not shrink; a migration leaves current_node unknown.
func (r *containerResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var was, want containerModel
	resp.Diagnostics.Append(req.State.Get(ctx, &was)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &want)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if known(want.SizeGiB) && known(was.SizeGiB) && want.SizeGiB.ValueInt64() < was.SizeGiB.ValueInt64() {
		resp.Diagnostics.AddAttributeError(path.Root("size_gib"), "A disk does not shrink",
			fmt.Sprintf("rootfs: %d GiB → %d GiB: a disk only grows.", was.SizeGiB.ValueInt64(), want.SizeGiB.ValueInt64()))
	}
	if !want.Node.IsUnknown() && !want.Node.Equal(was.Node) {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("current_node"), types.StringUnknown())...)
	}
	var had, wanted []ctMountModel
	if known(was.Mounts) && known(want.Mounts) {
		resp.Diagnostics.Append(was.Mounts.ElementsAs(ctx, &had, false)...)
		resp.Diagnostics.Append(want.Mounts.ElementsAs(ctx, &wanted, false)...)
	}
	if len(wanted) < len(had) {
		resp.Diagnostics.AddAttributeError(path.Root("mounts"), "A mount point stays",
			fmt.Sprintf("%d mount points → %d: the API detaches no mount point of a container — it stays while the "+
				"container is; keep it in the list.", len(had), len(wanted)))
	}
	for i := 0; i < len(had) && i < len(wanted); i++ {
		at := path.Root("mounts").AtListIndex(i)
		if known(wanted[i].Path) && wanted[i].Path.ValueString() != had[i].Path.ValueString() {
			resp.Diagnostics.AddAttributeError(at.AtName("path"), "A mount point's path stays",
				fmt.Sprintf("mp%d: %s → %s: a mount point keeps its path (add another one).", i,
					had[i].Path.ValueString(), wanted[i].Path.ValueString()))
		}
		if known(wanted[i].SizeGiB) && wanted[i].SizeGiB.ValueInt64() < had[i].SizeGiB.ValueInt64() {
			resp.Diagnostics.AddAttributeError(at.AtName("size_gib"), "A disk does not shrink",
				fmt.Sprintf("mp%d: %d GiB → %d GiB: a disk only grows.", i, had[i].SizeGiB.ValueInt64(),
					wanted[i].SizeGiB.ValueInt64()))
		}
	}
}

func (r *containerResource) ctPath(m containerModel) string {
	return fmt.Sprintf("/containers/%s/%d", url.PathEscape(m.Cluster.ValueString()), m.VMID.ValueInt64())
}

func (r *containerResource) config(ctx context.Context, m containerModel) (*vmConfig, string, error) {
	resp, err := r.c.Do(ctx, client.Request{Path: r.ctPath(m) + "/config"})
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

// ctNetOf is a container's adapter («name=eth0,hwaddr=…,bridge=vmbr0,ip=…,gw=…,tag=…,firewall=1»).
func ctNetOf(value string) ctNetModel {
	n := ctNetModel{VLAN: types.Int64Null(), IP: types.StringNull(), GW: types.StringNull(),
		Firewall: types.BoolValue(false), MAC: types.StringNull(), Bridge: types.StringNull()}
	for _, part := range strings.Split(value, ",") {
		k, v, _ := strings.Cut(part, "=")
		switch k {
		case "bridge":
			n.Bridge = types.StringValue(v)
		case "tag":
			n.VLAN = asInt64(v)
		case "ip":
			n.IP = types.StringValue(v)
		case "gw":
			n.GW = types.StringValue(v)
		case "hwaddr":
			n.MAC = types.StringValue(strings.ToUpper(v))
		case "firewall":
			n.Firewall = types.BoolValue(v == "1")
		}
	}
	return n
}

func (m *containerModel) fill(ctx context.Context, c *vmConfig, diags *diag.Diagnostics) {
	m.Name = types.StringValue(c.str("hostname"))
	m.Description = strOrNull(description(c.str("description")))
	tags, folder := tagsOf(c.str("tags"))
	m.Tags, m.FolderID = setOrNull(ctx, tags, diags), folder
	m.Pool = types.StringNull()
	if c.Guest.Pool != nil && *c.Guest.Pool != "" {
		m.Pool = types.StringValue(*c.Guest.Pool)
	}
	m.CurrentNode = types.StringValue(c.Guest.Node)
	if m.Node.IsNull() || m.Node.IsUnknown() {
		m.Node = types.StringValue(c.Guest.Node)
	}
	m.Started = types.BoolValue(c.Guest.Status == "running")
	m.OnBoot, m.Protection = types.BoolValue(on(c.Config["onboot"])), types.BoolValue(on(c.Config["protection"]))
	m.Cores, m.Memory, m.Swap = asInt64(c.Config["cores"]), asInt64(c.Config["memory"]), asInt64(c.Config["swap"])
	if m.Cores.IsNull() {
		m.Cores = types.Int64Value(1)
	}
	if m.Memory.IsNull() {
		m.Memory = types.Int64Value(512)
	}
	if m.Swap.IsNull() {
		m.Swap = types.Int64Value(512)
	}
	m.Privileged = types.BoolValue(!on(c.Config["unprivileged"]))
	rootfs := c.str("rootfs")
	m.SizeGiB = types.Int64Value(gib(rootfs))
	if store, _, ok := strings.Cut(rootfs, ":"); ok && (m.Storage.IsNull() || m.Storage.IsUnknown()) {
		m.Storage = types.StringValue(store)
	}
	m.Network = objectOf(ctx, ctNetTypes, ctNetOf(c.str("net0")), diags)
	more := []ctNetModel{}
	for _, k := range ctMoreKeys(c.Config) {
		more = append(more, ctNetOf(c.str(k)))
	}
	m.More = listOfObjects(ctx, ctNetTypes, more, diags)
	mounts := []ctMountModel{}
	for _, k := range ctMountKeys(c.Config) {
		mounts = append(mounts, ctMountOf(c.str(k)))
	}
	m.Mounts = listOfObjects(ctx, ctMountTypes, mounts, diags)
}

// ctMoreKeys are the adapters after the first (net1, net2, …), in order.
func ctMoreKeys(conf map[string]any) []string {
	return slices.DeleteFunc(netKeys(conf), func(k string) bool { return k == "net0" })
}

// ctMountKeys are the mount points (mp0, mp1, …), in their numbers' order.
func ctMountKeys(conf map[string]any) []string {
	var keys []string
	for k := range conf {
		if ctMountKeyRE.MatchString(k) {
			keys = append(keys, k)
		}
	}
	slices.SortFunc(keys, func(a, b string) int {
		x, _ := strconv.Atoi(a[2:])
		y, _ := strconv.Atoi(b[2:])
		return x - y
	})
	return keys
}

// ctMountOf is a mount point of EVI's («ceph-vm:vm-200-disk-1,mp=/data,size=8G»).
func ctMountOf(value string) ctMountModel {
	m := ctMountModel{Path: types.StringNull(), Storage: types.StringNull(), SizeGiB: types.Int64Value(gib(value))}
	if store, _, ok := strings.Cut(value, ":"); ok && !strings.Contains(store, ",") {
		m.Storage = types.StringValue(store)
	}
	for _, part := range strings.Split(value, ",") {
		if k, v, _ := strings.Cut(part, "="); k == "mp" {
			m.Path = types.StringValue(v)
		}
	}
	return m
}

func (r *containerResource) read(ctx context.Context, m *containerModel, p private, diags *diag.Diagnostics) bool {
	c, etag, err := r.config(ctx, *m)
	if err != nil {
		fail(diags, "Cannot read the container", err)
		return true
	}
	if c == nil {
		return false
	}
	m.ID = types.StringValue(fmt.Sprintf("%s/%d", m.Cluster.ValueString(), m.VMID.ValueInt64()))
	m.fill(ctx, c, diags)
	keepETag(ctx, p, etag, diags)
	return true
}

func (r *containerResource) make(ctx context.Context, m containerModel, diags *diag.Diagnostics) int64 {
	var n ctNetModel
	as(ctx, m.Network, &n, diags)
	body := map[string]any{"cluster": m.Cluster.ValueString(), "node": m.Node.ValueString(),
		"name": m.Name.ValueString(), "storage": m.Storage.ValueString(), "bridge": n.Bridge.ValueString(),
		"ostemplate": m.OSTemplate.ValueString(), "privileged": m.Privileged.ValueBool(), "start": false}
	if known(n.VLAN) {
		body["vlan"] = n.VLAN.ValueInt64()
	}
	if known(n.IP) {
		body["ip"] = n.IP.ValueString()
	}
	if known(n.GW) {
		body["gw"] = n.GW.ValueString()
	}
	for k, v := range map[string]types.Int64{"vmid": m.VMID, "cores": m.Cores, "memory": m.Memory, "swap": m.Swap,
		"disk_gib": m.SizeGiB} {
		if known(v) {
			body[k] = v.ValueInt64()
		}
	}
	for k, v := range map[string]types.String{"password": m.Password, "pool": m.Pool, "description": m.Description} {
		if known(v) {
			body[k] = v.ValueString()
		}
	}
	if known(m.SSHKeys) {
		body["ssh_keys"] = strings.Join(stringsOfList(ctx, m.SSHKeys, diags), "\n")
	}
	if known(m.OnBoot) {
		body["onboot"] = m.OnBoot.ValueBool()
	}
	resp, _, err := r.c.Change(ctx, client.Request{Method: "POST", Path: "/containers", Body: body})
	if err != nil {
		fail(diags, "Cannot make the container", err)
		return 0
	}
	var got struct {
		VMID int64 `json:"vmid"`
	}
	if resp == nil || resp.JSON(&got) != nil || got.VMID == 0 {
		diags.AddError("Cannot make the container", "the API did not say the new container's number")
		return 0
	}
	return got.VMID
}

// converge makes the container what want says, from what it is now (was — the state before; nil — just made).
func (r *containerResource) converge(ctx context.Context, want containerModel, was *containerModel, etag string,
	diags *diag.Diagnostics) {
	c, _, err := r.config(ctx, want)
	if err != nil || c == nil {
		fail(diags, "Cannot read the container", orGone(err))
		return
	}
	var have containerModel
	have.Cluster, have.VMID, have.Node, have.Storage = want.Cluster, want.VMID, want.Node, want.Storage
	have.fill(ctx, c, diags)
	calls := &vmCalls{c: r.c, base: r.ctPath(want), etag: etag}
	step := func(what string, err error) bool {
		if err != nil {
			fail(diags, what, err)
			return false
		}
		return true
	}
	opts := map[string]any{}
	if want.Name.ValueString() != have.Name.ValueString() {
		opts["name"] = want.Name.ValueString()
	}
	if !want.Description.IsUnknown() && want.Description.ValueString() != have.Description.ValueString() {
		opts["description"] = want.Description.ValueString()
	}
	if !want.Tags.IsUnknown() {
		w, h := stringsOf(ctx, want.Tags, diags), stringsOf(ctx, have.Tags, diags)
		slices.Sort(w)
		slices.Sort(h)
		if !slices.Equal(w, h) {
			opts["tags"] = append([]string{}, w...)
		}
	}
	for k, pair := range map[string][2]types.Bool{"onboot": {want.OnBoot, have.OnBoot},
		"protection": {want.Protection, have.Protection}} {
		if known(pair[0]) && pair[0].ValueBool() != pair[1].ValueBool() {
			opts[k] = pair[0].ValueBool()
		}
	}
	if len(opts) > 0 {
		if _, err := calls.config(ctx, "PATCH", "/config/options", opts); !step("Cannot change the container's options", err) {
			return
		}
	}
	res := map[string]any{}
	for k, pair := range map[string][2]types.Int64{"cores": {want.Cores, have.Cores},
		"memory": {want.Memory, have.Memory}, "swap": {want.Swap, have.Swap}} {
		if known(pair[0]) && pair[0].ValueInt64() != pair[1].ValueInt64() {
			res[k] = pair[0].ValueInt64()
		}
	}
	if len(res) > 0 {
		if _, err := calls.config(ctx, "PATCH", "/config/resources", res); !step("Cannot change the container's "+
			"processors and memory", err) {
			return
		}
	}
	if known(want.SizeGiB) {
		if grow := want.SizeGiB.ValueInt64() - have.SizeGiB.ValueInt64(); grow < 0 {
			step("Cannot change the container's disk", fmt.Errorf("rootfs is %d GiB: a disk does not shrink to %d GiB",
				have.SizeGiB.ValueInt64(), want.SizeGiB.ValueInt64()))
			return
		} else if grow > 0 {
			if _, err := calls.config(ctx, "POST", "/disks/rootfs/resize", map[string]any{"grow_gib": grow}); !step(
				"Cannot grow the container's disk", err) {
				return
			}
		}
	}
	var wn, hn ctNetModel
	if as(ctx, want.Network, &wn, diags) && as(ctx, have.Network, &hn, diags) {
		if spec := ctNicSpec(wn, hn); len(spec) > 0 {
			if _, err := calls.config(ctx, "PATCH", "/nics/net0", spec); !step("Cannot change the container's adapter", err) {
				return
			}
		}
	}
	if !r.extras(ctx, calls, c.Config, want, have, step, diags) {
		return
	}
	guest := fmt.Sprintf("%s/%d", want.Cluster.ValueString(), want.VMID.ValueInt64())
	if !want.Pool.Equal(have.Pool) && !want.Pool.IsUnknown() {
		to := "-"
		if !want.Pool.IsNull() {
			to = want.Pool.ValueString()
		}
		if !step("Cannot move the container to its pool", calls.other(ctx, "POST", "/pools/"+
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
		if !step("Cannot move the container to its folder", calls.other(ctx, "POST", "/folders/"+to+"/members",
			map[string]any{"guests": []string{guest}})) {
			return
		}
	}
	if was != nil && known(want.Node) && want.Node.ValueString() != was.Node.ValueString() &&
		want.Node.ValueString() != have.CurrentNode.ValueString() {
		if !step("Cannot migrate the container", calls.other(ctx, "POST", r.ctPath(want)+"/migrate",
			map[string]any{"target": want.Node.ValueString()})) {
			return
		}
	}
	if known(want.Started) && want.Started.ValueBool() != have.Started.ValueBool() {
		if want.Started.ValueBool() {
			step("Cannot start the container", calls.other(ctx, "POST", r.ctPath(want)+"/power/start", map[string]any{}))
		} else if err := calls.other(ctx, "POST", r.ctPath(want)+"/power/shutdown", map[string]any{}); err != nil {
			step("Cannot stop the container", calls.other(ctx, "POST", r.ctPath(want)+"/power/stop", map[string]any{}))
		}
	}
}

// extras makes the adapters after the first and the mount points the wanted ones (a list not known — not managed):
// an adapter changed, added or — one past the list's end — removed; a mount point moved, grown or added.
func (r *containerResource) extras(ctx context.Context, calls *vmCalls, conf map[string]any, want, have containerModel,
	step func(string, error) bool, diags *diag.Diagnostics) bool {
	if known(want.More) {
		var w, h []ctNetModel
		diags.Append(want.More.ElementsAs(ctx, &w, false)...)
		diags.Append(have.More.ElementsAs(ctx, &h, false)...)
		keys := ctMoreKeys(conf)
		for i, n := range w {
			if i < len(h) {
				if spec := ctNicSpec(n, h[i]); len(spec) > 0 {
					if _, err := calls.config(ctx, "PATCH", "/nics/"+keys[i], spec); !step("Cannot change the "+
						"container's adapter "+keys[i], err) {
						return false
					}
				}
				continue
			}
			if _, err := calls.config(ctx, "POST", "/nics", ctNicNew(n)); !step("Cannot add the container's adapter", err) {
				return false
			}
		}
		for i := len(h) - 1; i >= len(w); i-- {
			if _, err := calls.config(ctx, "DELETE", "/nics/"+keys[i], nil); !step("Cannot remove the container's "+
				"adapter "+keys[i], err) {
				return false
			}
		}
	}
	if known(want.Mounts) {
		var w, h []ctMountModel
		diags.Append(want.Mounts.ElementsAs(ctx, &w, false)...)
		diags.Append(have.Mounts.ElementsAs(ctx, &h, false)...)
		keys := ctMountKeys(conf)
		for i, mp := range w {
			if i >= len(h) {
				if _, err := calls.config(ctx, "POST", "/disks", map[string]any{"storage": mp.Storage.ValueString(),
					"size_gib": mp.SizeGiB.ValueInt64(), "mountpoint": mp.Path.ValueString()}); !step(
					"Cannot add the container's mount point "+mp.Path.ValueString(), err) {
					return false
				}
				continue
			}
			if mp.Storage.ValueString() != h[i].Storage.ValueString() {
				if _, err := calls.config(ctx, "POST", "/disks/"+keys[i]+"/move", map[string]any{
					"storage": mp.Storage.ValueString()}); !step("Cannot move the container's mount point "+keys[i], err) {
					return false
				}
			}
			if grow := mp.SizeGiB.ValueInt64() - h[i].SizeGiB.ValueInt64(); grow > 0 {
				if _, err := calls.config(ctx, "POST", "/disks/"+keys[i]+"/resize", map[string]any{"grow_gib": grow}); !step(
					"Cannot grow the container's mount point "+keys[i], err) {
					return false
				}
			}
		}
	}
	return !diags.HasError()
}

// ctNicNew is a new adapter of the container: every setting it is given.
func ctNicNew(n ctNetModel) map[string]any {
	out := map[string]any{"bridge": n.Bridge.ValueString()}
	if known(n.VLAN) {
		out["vlan"] = n.VLAN.ValueInt64()
	}
	if known(n.IP) {
		out["ip"] = n.IP.ValueString()
	}
	if known(n.GW) {
		out["gw"] = n.GW.ValueString()
	}
	if known(n.Firewall) {
		out["firewall"] = n.Firewall.ValueBool()
	}
	if known(n.MAC) {
		out["mac"] = n.MAC.ValueString()
	}
	return out
}

// ctNicSpec is what differs of the container's first adapter (null removes a setting).
func ctNicSpec(w, h ctNetModel) map[string]any {
	out := map[string]any{}
	if w.Bridge.ValueString() != h.Bridge.ValueString() {
		out["bridge"] = w.Bridge.ValueString()
	}
	switch {
	case w.VLAN.IsNull() && !h.VLAN.IsNull():
		out["vlan"] = nil
	case !w.VLAN.IsNull() && w.VLAN.ValueInt64() != h.VLAN.ValueInt64():
		out["vlan"] = w.VLAN.ValueInt64()
	}
	if known(w.IP) && w.IP.ValueString() != h.IP.ValueString() {
		out["ip"] = w.IP.ValueString()
	}
	switch {
	case w.GW.IsNull() && !h.GW.IsNull():
		out["gw"] = nil
	case !w.GW.IsNull() && w.GW.ValueString() != h.GW.ValueString():
		out["gw"] = w.GW.ValueString()
	}
	if known(w.Firewall) && w.Firewall.ValueBool() != h.Firewall.ValueBool() {
		out["firewall"] = w.Firewall.ValueBool()
	}
	if known(w.MAC) && w.MAC.ValueString() != h.MAC.ValueString() {
		out["mac"] = w.MAC.ValueString()
	}
	return out
}

func (r *containerResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m containerModel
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
	got := m
	if r.read(ctx, &got, resp.Private, &resp.Diagnostics) {
		resp.Diagnostics.Append(resp.State.Set(ctx, got)...)
	}
}

func (r *containerResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m containerModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	if !r.read(ctx, &m, resp.Private, &resp.Diagnostics) {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *containerResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, was containerModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &was)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, vmTimeout)
	defer cancel()
	r.converge(ctx, m, &was, etagOf(ctx, req.Private), &resp.Diagnostics)
	got := m
	if r.read(ctx, &got, resp.Private, &resp.Diagnostics) {
		resp.Diagnostics.Append(resp.State.Set(ctx, got)...)
	}
}

func (r *containerResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m containerModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, vmTimeout)
	defer cancel()
	c, _, err := r.config(ctx, m)
	if err != nil {
		fail(&resp.Diagnostics, "Cannot read the container", err)
		return
	}
	if c == nil {
		return
	}
	if c.Guest.Status == "running" {
		if _, _, err := r.c.Change(ctx, client.Request{Method: "POST", Path: r.ctPath(m) + "/power/stop",
			Body: map[string]any{}}); err != nil {
			fail(&resp.Diagnostics, "Cannot stop the container", err)
			return
		}
	}
	_, _, err = r.c.Change(ctx, client.Request{Method: "DELETE", Path: r.ctPath(m),
		Query: url.Values{"confirm": {c.str("hostname")}}})
	if err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Cannot delete the container", err)
	}
}

func (r *containerResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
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
