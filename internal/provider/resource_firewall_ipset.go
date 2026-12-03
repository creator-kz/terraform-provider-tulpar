// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

func init() {
	resources = append(resources, func() resource.Resource { return &ipsetResource{base: needing("objects.etag")} })
}

// ipsetResource is an IP set of a cluster's or a guest's firewall with its entries.
type ipsetResource struct{ base }

var (
	_ resource.ResourceWithImportState    = &ipsetResource{}
	_ resource.ResourceWithValidateConfig = &ipsetResource{}
)

type ipsetModel struct {
	ID      types.String `tfsdk:"id"`
	Scope   types.String `tfsdk:"scope"`
	Cluster types.String `tfsdk:"cluster"`
	VMID    types.Int64  `tfsdk:"vmid"`
	Name    types.String `tfsdk:"name"`
	Comment types.String `tfsdk:"comment"`
	Entry   types.Set    `tfsdk:"entry"`
}

func (m ipsetModel) where() placeIn { return placeIn{Scope: m.Scope, Cluster: m.Cluster, VMID: m.VMID} }

type entryModel struct {
	CIDR    types.String `tfsdk:"cidr"`
	NoMatch types.Bool   `tfsdk:"nomatch"`
	Comment types.String `tfsdk:"comment"`
}

var entryTypes = map[string]attr.Type{"cidr": types.StringType, "nomatch": types.BoolType, "comment": types.StringType}

func (r *ipsetResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_firewall_ipset"
}

func (r *ipsetResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attrs := placeAttrs([]string{"cluster", "vm", "container"}, "Whose set: `cluster`, `vm` or `container` "+
		"(a guest's `ipfilter-netN` lists the addresses its card may use when `ipfilter` is on).")
	attrs["id"] = schema.StringAttribute{Computed: true, PlanModifiers: keepID,
		MarkdownDescription: "`cluster/c1/admins`, `vm/c1/101/ipfilter-net0`."}
	attrs["name"] = schema.StringAttribute{Required: true, PlanModifiers: replace,
		MarkdownDescription: "A Latin letter, then letters, digits, `-` and `_` (up to 64); `+name` in a rule.",
		Validators: []validator.String{stringvalidator.RegexMatches(setNameRE,
			"must be a Latin letter, then letters, digits, - and _ (up to 64)")}}
	attrs["comment"] = schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString(""),
		MarkdownDescription: "A comment, one line.",
		Validators:          comment(false)}
	// no defaults inside a set's elements: the framework could not pair a configured element with its planned one
	attrs["entry"] = schema.SetNestedAttribute{Optional: true, Computed: true,
		PlanModifiers:       []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
		MarkdownDescription: "The addresses and networks in it — all of them; left out, the entries are not managed.",
		NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
			"cidr": schema.StringAttribute{Required: true, MarkdownDescription: "`10.0.0.5` or `10.0.0.0/24`."},
			"nomatch": schema.BoolAttribute{Optional: true, Validators: []validator.Bool{onlyTrue{}},
				MarkdownDescription: "`true` — the entry is excluded from the set; leave it out otherwise."},
			"comment": schema.StringAttribute{Optional: true, Validators: comment(true),
				MarkdownDescription: "One line of up to 200 characters."},
		}}}
	resp.Schema = schema.Schema{
		MarkdownDescription: "An IP set of a cluster's or a guest's firewall with its entries (`+name` in a rule).",
		Attributes:          attrs}
}

func (r *ipsetResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m ipsetModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if !resp.Diagnostics.HasError() {
		m.where().check(&resp.Diagnostics)
	}
}

func (r *ipsetResource) path(m ipsetModel) (fwPlace, string, error) {
	pl, err := m.where().resolve()
	if err != nil {
		return pl, "", err
	}
	return pl, pl.base() + "/ipsets/" + url.PathEscape(m.Name.ValueString()), nil
}

type entry struct {
	CIDR    string
	NoMatch bool
	Comment string
}

func (r *ipsetResource) read(ctx context.Context, m *ipsetModel, p private, diags *diag.Diagnostics) bool {
	pl, ipath, err := r.path(*m)
	if err != nil {
		diags.AddError("Where", err.Error())
		return true
	}
	resp, err := r.c.Do(ctx, client.Request{Path: ipath})
	if err != nil {
		if client.IsNotFound(err) {
			return false
		}
		fail(diags, "Cannot read the IP set", err)
		return true
	}
	var got struct {
		Comment string           `json:"comment"`
		Entries []map[string]any `json:"entries"`
		ETag    string           `json:"etag"`
	}
	if err := resp.JSON(&got); err != nil {
		diags.AddError("Cannot read the IP set", err.Error())
		return true
	}
	items := []attr.Value{}
	for _, e := range got.Entries {
		cidr, _ := e["cidr"].(string)
		comment, _ := e["comment"].(string)
		nomatch := types.BoolNull()
		if truthy(e["nomatch"]) {
			nomatch = types.BoolValue(true)
		}
		obj, d := types.ObjectValue(entryTypes, map[string]attr.Value{"cidr": types.StringValue(cidr),
			"nomatch": nomatch, "comment": strOrNull(comment)})
		diags.Append(d...)
		items = append(items, obj)
	}
	set, d := types.SetValue(types.ObjectType{AttrTypes: entryTypes}, items)
	diags.Append(d...)
	m.ID = types.StringValue(pl.id() + "/" + m.Name.ValueString())
	m.Comment, m.Entry = types.StringValue(got.Comment), set
	etag := resp.ETag
	if etag == "" {
		etag = got.ETag
	}
	keepETag(ctx, p, etag, diags)
	return true
}

func (r *ipsetResource) entries(ctx context.Context, s types.Set, diags *diag.Diagnostics) map[string]entry {
	out := map[string]entry{}
	var es []entryModel
	diags.Append(s.ElementsAs(ctx, &es, false)...)
	for _, e := range es {
		out[e.CIDR.ValueString()] = entry{CIDR: e.CIDR.ValueString(), NoMatch: e.NoMatch.ValueBool(),
			Comment: e.Comment.ValueString()}
	}
	return out
}

// sync makes the set's comment and entries the plan's: the first call carries the ETag read, the rest none (each
// call changes the set's ETag). Entries left out of the configuration are not touched.
func (r *ipsetResource) sync(ctx context.Context, m ipsetModel, was *ipsetModel, etag string, diags *diag.Diagnostics) {
	_, ipath, err := r.path(m)
	if err != nil {
		diags.AddError("Where", err.Error())
		return
	}
	call := func(method, p string, body any) bool {
		_, _, err := r.c.Change(ctx, client.Request{Method: method, Path: p, Body: body, IfMatch: etag})
		etag = ""
		if err != nil {
			fail(diags, "Cannot change the IP set", err)
			return false
		}
		return true
	}
	if was == nil || !m.Comment.Equal(was.Comment) {
		if !call("PUT", ipath, map[string]any{"comment": m.Comment.ValueString()}) {
			return
		}
	}
	if m.Entry.IsNull() || m.Entry.IsUnknown() {
		return
	}
	want := r.entries(ctx, m.Entry, diags)
	have := map[string]entry{}
	if was != nil && !was.Entry.IsNull() && !was.Entry.IsUnknown() {
		have = r.entries(ctx, was.Entry, diags)
	}
	for _, k := range sortedKeys(have) {
		if w, ok := want[k]; !ok || w != have[k] {
			if !call("DELETE", ipath+"/entries/"+url.PathEscape(strings.ReplaceAll(k, "/", "-")), nil) {
				return
			}
		}
	}
	for _, k := range sortedKeys(want) {
		if h, ok := have[k]; !ok || h != want[k] {
			w := want[k]
			b := map[string]any{"cidr": w.CIDR, "nomatch": w.NoMatch}
			if w.Comment != "" {
				b["comment"] = w.Comment
			}
			if !call("POST", ipath+"/entries", b) {
				return
			}
		}
	}
}

func sortedKeys(m map[string]entry) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func (r *ipsetResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m ipsetModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	probe := m
	if r.read(ctx, &probe, nil, &resp.Diagnostics) {
		if !resp.Diagnostics.HasError() {
			resp.Diagnostics.AddError("The IP set exists", fmt.Sprintf("Import it: terraform import <address> %s",
				probe.ID.ValueString()))
		}
		return
	}
	r.sync(ctx, m, nil, "", &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *ipsetResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m ipsetModel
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

func (r *ipsetResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, was ipsetModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &was)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	r.sync(ctx, m, &was, etagOf(ctx, req.Private), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *ipsetResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m ipsetModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	_, ipath, err := r.path(m)
	if err != nil {
		resp.Diagnostics.AddError("Where", err.Error())
		return
	}
	_, _, err = r.c.Change(ctx, client.Request{Method: "DELETE", Path: ipath, IfMatch: etagOf(ctx, req.Private)})
	if err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Cannot delete the IP set", err)
	}
}

func (r *ipsetResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	pl, rest, err := parsePlace(req.ID)
	if err != nil || len(rest) != 1 || pl.Scope == "group" || pl.Scope == "node" {
		resp.Diagnostics.AddError("Bad import id", "cluster/<cluster>/<set>, vm/<cluster>/<vmid>/<set> or "+
			"container/<cluster>/<vmid>/<set> is expected")
		return
	}
	resp.Diagnostics.Append(pl.setInto(ctx, resp.State.SetAttribute)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), rest[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
