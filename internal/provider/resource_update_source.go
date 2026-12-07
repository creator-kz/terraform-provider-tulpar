// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"net/url"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

func init() {
	resources = append(resources, func() resource.Resource { return &updateSourceResource{base: needing("updates")} })
}

// updateSourceResource is where the site takes its releases («Обновления»): the address, the channel, the proxy.
// One per site; destroying it leaves the source as it is.
type updateSourceResource struct{ base }

var _ resource.ResourceWithImportState = &updateSourceResource{}

type updateSourceModel struct {
	ID                     types.String `tfsdk:"id"`
	URL                    types.String `tfsdk:"url"`
	Channel                types.String `tfsdk:"channel"`
	Proxy                  types.String `tfsdk:"proxy"`
	ProxyPasswordWO        types.String `tfsdk:"proxy_password_wo"`
	ProxyPasswordWOVersion types.Int64  `tfsdk:"proxy_password_wo_version"`
	ProxyPasswordSet       types.Bool   `tfsdk:"proxy_password_set"`
}

// noPasswordInProxy: the proxy's address never carries its password (that is proxy_password_wo).
type noPasswordInProxy struct{}

func (noPasswordInProxy) Description(context.Context) string {
	return "a proxy's address without its password"
}
func (n noPasswordInProxy) MarkdownDescription(ctx context.Context) string {
	return n.Description(ctx)
}
func (noPasswordInProxy) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	u, err := url.Parse(req.ConfigValue.ValueString())
	if err != nil || u.User == nil {
		return
	}
	if _, has := u.User.Password(); has {
		resp.Diagnostics.AddAttributeError(req.Path, "A password in the proxy's address",
			"The proxy's password is written only: give it in proxy_password_wo (Terraform 1.11+ or OpenTofu "+
				"1.11+), the address with the name only — http://name@proxy:3128.")
	}
}

func (r *updateSourceResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_update_source"
}

func (r *updateSourceResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Where the site takes its releases («Обновления»): the vendor's address or a mirror, the " +
			"channel, the proxy. Destroying the resource leaves the source as it is. Rights: «Обновления» " +
			"(updates.manage) at «/»; the licence's function «обновления».",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: keepID, MarkdownDescription: "`source`."},
			"url": schema.StringAttribute{Required: true,
				MarkdownDescription: "The address of the releases (https), or `\"\"` — none."},
			"channel": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("stable"),
				Validators:          []validator.String{stringvalidator.OneOf("stable", "testing")},
				MarkdownDescription: "`stable` (by default) or `testing`."},
			"proxy": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString(""),
				Validators: []validator.String{noPasswordInProxy{}},
				MarkdownDescription: "The site's proxy, `http://proxy:3128` (by default none); with a password — " +
					"`http://name@proxy:3128` and `proxy_password_wo`."},
			"proxy_password_wo": schema.StringAttribute{Optional: true, Sensitive: true, WriteOnly: true,
				Validators: []validator.String{stringvalidator.LengthBetween(1, 256)},
				MarkdownDescription: "The proxy's password. Write-only (Terraform 1.11+ or OpenTofu 1.11+): never in " +
					"the plan or the state; written when the resource is made and when `proxy_password_wo_version` " +
					"changes — a new version without it removes it. It does not follow the proxy to another host " +
					"unless written again (the site refuses)."},
			"proxy_password_wo_version": schema.Int64Attribute{Optional: true,
				MarkdownDescription: "Change it (1, 2, …) to write `proxy_password_wo` again."},
			"proxy_password_set": schema.BoolAttribute{Computed: true,
				PlanModifiers: []planmodifier.Bool{keepUnlessWritten{versions: []string{"proxy_password_wo_version"},
					strings: []string{"proxy"}}},
				MarkdownDescription: "Whether the site keeps a password of the proxy (it is never read back)."},
		},
	}
}

func (r *updateSourceResource) read(ctx context.Context, m *updateSourceModel, p private, diags *diag.Diagnostics) {
	resp, err := r.c.Do(ctx, client.Request{Path: "/updates/source"})
	if err != nil {
		fail(diags, "Cannot read the source of updates", err)
		return
	}
	var got map[string]any
	if err := resp.JSON(&got); err != nil {
		fail(diags, "Cannot read the source of updates", err)
		return
	}
	keepETag(ctx, p, resp.ETag, diags)
	m.ID = types.StringValue("source")
	m.URL, m.Channel = types.StringValue(asString(got["url"])), types.StringValue(asString(got["channel"]))
	m.Proxy = types.StringValue(asString(got["proxy"]))
	m.ProxyPasswordSet = types.BoolValue(truthy(got["proxy_password_set"]))
	m.ProxyPasswordWO = types.StringNull()
}

func (r *updateSourceResource) put(ctx context.Context, m updateSourceModel, password *any, etag string, diags *diag.Diagnostics) {
	body := map[string]any{"url": m.URL.ValueString(), "channel": m.Channel.ValueString(),
		"proxy": m.Proxy.ValueString()}
	if password != nil {
		body["proxy_password"] = *password
	}
	if _, _, err := r.c.Change(ctx, client.Request{Method: "PUT", Path: "/updates/source", Body: body,
		IfMatch: etag}); err != nil {
		fail(diags, "Cannot save the source of updates", err)
	}
}

func (r *updateSourceResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m updateSourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	var password *any
	if pw := configString(ctx, req.Config, "proxy_password_wo", &resp.Diagnostics); !pw.IsNull() {
		v := secretOrNil(pw)
		password = &v
	}
	probe := m
	r.read(ctx, &probe, resp.Private, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	r.put(ctx, m, password, etagOf(ctx, resp.Private), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *updateSourceResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m updateSourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *updateSourceResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m updateSourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	var password *any
	if versionChanged(ctx, req.State, req.Plan, "proxy_password_wo_version", &resp.Diagnostics) {
		v := secretOrNil(configString(ctx, req.Config, "proxy_password_wo", &resp.Diagnostics))
		password = &v
	}
	r.put(ctx, m, password, etagOf(ctx, req.Private), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

// Delete leaves the source as it is.
func (r *updateSourceResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {
}

func (r *updateSourceResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if req.ID != "source" {
		resp.Diagnostics.AddError("Bad import id", "the site has one source of updates: import it as «source»")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), "source")...)
}
