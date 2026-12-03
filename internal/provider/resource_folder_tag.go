// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

func init() {
	resources = append(resources,
		func() resource.Resource { return &folderResource{base: needing("folders")} },
		func() resource.Resource { return &tagResource{base: needing("tags")} })
}

// --- tulpar_folder ---------------------------------------------------------------------------------------------------

type folderResource struct{ base }

type folderModel struct {
	ID       types.String `tfsdk:"id"`
	Name     types.String `tfsdk:"name"`
	ParentID types.Int64  `tfsdk:"parent_id"`
	Path     types.String `tfsdk:"path"`
}

func (r *folderResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_folder"
}

func (r *folderResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A folder of VMs and templates — one tree for the site, up to 8 levels. A folder gives no " +
			"rights; a guest is put into it by its own `folder_id`. Only an empty folder is deleted.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "The folder's number.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"name": schema.StringAttribute{Required: true, MarkdownDescription: "Up to 64 characters, no «/».",
				Validators: []validator.String{stringvalidator.LengthBetween(1, 64),
					stringvalidator.RegexMatches(regexp.MustCompile(`^[^/]+$`), "a folder's name has no «/»")}},
			"parent_id": schema.Int64Attribute{Optional: true,
				MarkdownDescription: "The folder above it; none — at the top."},
			"path": schema.StringAttribute{Computed: true,
				MarkdownDescription: "Its path from the top as the console shows it, «a / b / c»."},
		},
	}
}

func (r *folderResource) body(m folderModel) map[string]any {
	b := map[string]any{"name": m.Name.ValueString(), "parent": nil}
	if !m.ParentID.IsNull() && !m.ParentID.IsUnknown() {
		b["parent"] = m.ParentID.ValueInt64()
	}
	return b
}

func (r *folderResource) read(ctx context.Context, m *folderModel, p private, diags *diag.Diagnostics) bool {
	resp, err := r.c.Do(ctx, client.Request{Path: "/folders/" + url.PathEscape(m.ID.ValueString())})
	if err != nil {
		if client.IsNotFound(err) {
			return false
		}
		fail(diags, "Cannot read the folder", err)
		return true
	}
	var got struct {
		ID     int64  `json:"id"`
		Name   string `json:"name"`
		Parent *int64 `json:"parent"`
		Path   string `json:"path"`
	}
	if err := resp.JSON(&got); err != nil {
		diags.AddError("Cannot read the folder", err.Error())
		return true
	}
	m.ID, m.Name = types.StringValue(strconv.FormatInt(got.ID, 10)), types.StringValue(got.Name)
	m.ParentID, m.Path = types.Int64PointerValue(got.Parent), types.StringValue(got.Path)
	keepETag(ctx, p, resp.ETag, diags)
	return true
}

func (r *folderResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m folderModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics, "folders") {
		return
	}
	out, err := r.c.Do(ctx, client.Request{Method: "POST", Path: "/folders", Body: r.body(m)})
	if err != nil {
		fail(&resp.Diagnostics, "Cannot create the folder", err)
		return
	}
	var got struct {
		ID json.Number `json:"id"`
	}
	if err := out.JSON(&got); err != nil || got.ID == "" {
		resp.Diagnostics.AddError("Cannot create the folder", fmt.Sprintf("the API gave no id: %s", out.Body))
		return
	}
	m.ID = types.StringValue(got.ID.String())
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *folderResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m folderModel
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

func (r *folderResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m folderModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics, "folders") {
		return
	}
	_, err := r.c.Do(ctx, client.Request{Method: "PUT", Path: "/folders/" + url.PathEscape(m.ID.ValueString()),
		Body: r.body(m), IfMatch: etagOf(ctx, req.Private)})
	if err != nil {
		fail(&resp.Diagnostics, "Cannot change the folder", err)
		return
	}
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *folderResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m folderModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	_, err := r.c.Do(ctx, client.Request{Method: "DELETE", Path: "/folders/" + url.PathEscape(m.ID.ValueString()),
		IfMatch: etagOf(ctx, req.Private)})
	if err != nil && !client.IsNotFound(err) {
		fail(&resp.Diagnostics, "Cannot delete the folder", err)
	}
}

func (r *folderResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if _, err := strconv.ParseInt(req.ID, 10, 64); err != nil {
		resp.Diagnostics.AddError("Bad import id", "a folder's number is expected")
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// --- tulpar_tag ------------------------------------------------------------------------------------------------------

type tagResource struct{ base }

type tagModel struct {
	ID    types.String `tfsdk:"id"`
	Name  types.String `tfsdk:"name"`
	Color types.String `tfsdk:"color"`
}

func (r *tagResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_tag"
}

func (r *tagResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The colour of a tag in the console. Guests carry tags by their own `tags`; deleting this " +
			"resource forgets the colour only, the guests keep the tag.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "Its name.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"name": schema.StringAttribute{Required: true, MarkdownDescription: "The tag, as guests carry it.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators: []validator.String{stringvalidator.RegexMatches(regexp.MustCompile(`^[a-z0-9_][a-z0-9_.+-]{0,63}$`),
					"lower-case Latin letters, digits and _ . + - (up to 64)")}},
			"color": schema.StringAttribute{Required: true, MarkdownDescription: "`#rrggbb`, lower case.",
				Validators: []validator.String{stringvalidator.RegexMatches(regexp.MustCompile(`^#[0-9a-f]{6}$`),
					"#rrggbb in lower case")}},
		},
	}
}

func (r *tagResource) put(ctx context.Context, m tagModel, diags *diag.Diagnostics) {
	_, err := r.c.Do(ctx, client.Request{Method: "PUT", Path: "/tags/" + url.PathEscape(m.Name.ValueString()),
		Body: map[string]any{"color": m.Color.ValueString()}})
	if err != nil && client.StatusOf(err) != 409 { // 409: the colour is that already
		fail(diags, "Cannot set the tag's colour", err)
	}
}

func (r *tagResource) read(ctx context.Context, m *tagModel, diags *diag.Diagnostics) bool {
	items, _, err := r.c.List(ctx, "/tags", nil)
	if err != nil {
		fail(diags, "Cannot read the tags", err)
		return true
	}
	for _, raw := range items {
		var t struct {
			Name  string  `json:"name"`
			Color *string `json:"color"`
		}
		if json.Unmarshal(raw, &t) == nil && strings.EqualFold(t.Name, m.Name.ValueString()) {
			if t.Color == nil || *t.Color == "" {
				return false
			}
			m.ID, m.Name, m.Color = types.StringValue(t.Name), types.StringValue(t.Name), types.StringValue(*t.Color)
			return true
		}
	}
	return false
}

func (r *tagResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m tagModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics, "tags") {
		return
	}
	r.put(ctx, m, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	m.ID = m.Name
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *tagResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m tagModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	if !r.read(ctx, &m, &resp.Diagnostics) {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *tagResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m tagModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics, "tags") {
		return
	}
	r.put(ctx, m, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *tagResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m tagModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	_, err := r.c.Do(ctx, client.Request{Method: "DELETE", Path: "/tags/" + url.PathEscape(m.Name.ValueString())})
	if err != nil && !client.IsNotFound(err) && client.StatusOf(err) != 409 {
		fail(&resp.Diagnostics, "Cannot forget the tag's colour", err)
	}
}

func (r *tagResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
