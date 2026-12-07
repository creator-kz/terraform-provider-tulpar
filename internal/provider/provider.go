// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

// Package provider is the provider «tulpar»: its settings, resources and data sources.
package provider

import (
	"context"
	"os"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

var _ provider.Provider = (*tulparProvider)(nil)

// New is the provider of a version (main sets it at build).
func New(version string) func() provider.Provider {
	return func() provider.Provider { return &tulparProvider{version: version} }
}

type tulparProvider struct {
	version string
}

type providerModel struct {
	Endpoint       types.String `tfsdk:"endpoint"`
	App            types.String `tfsdk:"app"`
	Secret         types.String `tfsdk:"secret"`
	CAFile         types.String `tfsdk:"ca_file"`
	ClientCertFile types.String `tfsdk:"client_cert_file"`
	ClientKeyFile  types.String `tfsdk:"client_key_file"`
	RequestTimeout types.String `tfsdk:"request_timeout"`
	Retries        types.Int64  `tfsdk:"retries"`
}

func (p *tulparProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "tulpar"
	resp.Version = p.version
}

func (p *tulparProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Tulpar VE through its integration API (`/api/v1`, port 8444 of the console's address). " +
			"The provider signs in as an application of Tulpar: give it a role with the privileges its resources need " +
			"(see the guide «Roles by task»).",
		Attributes: map[string]schema.Attribute{
			"endpoint": schema.StringAttribute{Optional: true,
				MarkdownDescription: "The API's address, `https://<console>:8444`. Environment: `TULPAR_API`."},
			"app": schema.StringAttribute{Optional: true,
				MarkdownDescription: "The application's name (Security → API applications). Environment: `TULPAR_APP`."},
			"secret": schema.StringAttribute{Optional: true, Sensitive: true,
				MarkdownDescription: "The application's secret. Environment: `TULPAR_SECRET`."},
			"ca_file": schema.StringAttribute{Optional: true,
				MarkdownDescription: "The site CA's certificate (PEM) the console's certificate is checked against; " +
					"none — the system's. Environment: `TULPAR_CA`."},
			"client_cert_file": schema.StringAttribute{Optional: true,
				MarkdownDescription: "The application's client certificate (PEM) when one is bound to it. " +
					"Environment: `TULPAR_CLIENT_CERT`."},
			"client_key_file": schema.StringAttribute{Optional: true,
				MarkdownDescription: "Its key (PEM). Environment: `TULPAR_CLIENT_KEY`."},
			"request_timeout": schema.StringAttribute{Optional: true,
				MarkdownDescription: "The time one request may take, a Go duration (`60s` when not set)."},
			"retries": schema.Int64Attribute{Optional: true,
				MarkdownDescription: "How many times a request refused for load (429, 503) or lost on the way is " +
					"repeated (`5` when not set); a change is repeated with its `Idempotency-Key`, never made twice. " +
					"The application's own pace — its changes a minute, its tasks at once (`api.limits` of the site) — " +
					"is waited out as the API says for up to 10 minutes a request without using these up; another job of " +
					"the site's platform (`busy`, one at a time) — for up to 60 minutes."},
		},
	}
}

func (p *tulparProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var m providerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	for name, v := range map[string]types.String{"endpoint": m.Endpoint, "app": m.App, "secret": m.Secret,
		"ca_file": m.CAFile, "client_cert_file": m.ClientCertFile, "client_key_file": m.ClientKeyFile} {
		if v.IsUnknown() {
			resp.Diagnostics.AddAttributeWarning(path.Root(name), "Unknown provider setting",
				"The provider is configured from a value known only after apply: its resources are planned as unknown.")
			return
		}
	}
	cfg := client.Config{
		Endpoint:       pick(m.Endpoint, "TULPAR_API"),
		App:            pick(m.App, "TULPAR_APP"),
		Secret:         pick(m.Secret, "TULPAR_SECRET"),
		CAFile:         pick(m.CAFile, "TULPAR_CA"),
		ClientCertFile: pick(m.ClientCertFile, "TULPAR_CLIENT_CERT"),
		ClientKeyFile:  pick(m.ClientKeyFile, "TULPAR_CLIENT_KEY"),
		Retries:        5,
		UserAgent:      "terraform-provider-tulpar/" + p.version,
	}
	if !m.Retries.IsNull() {
		cfg.Retries = int(m.Retries.ValueInt64())
	}
	if t := m.RequestTimeout.ValueString(); t != "" {
		d, err := time.ParseDuration(t)
		if err != nil || d <= 0 {
			resp.Diagnostics.AddAttributeError(path.Root("request_timeout"), "Bad request_timeout",
				"A Go duration such as 60s or 2m is expected.")
			return
		}
		cfg.RequestTimeout = d
	}
	if cfg.Endpoint == "" {
		resp.Diagnostics.AddAttributeError(path.Root("endpoint"), "No endpoint",
			"Give the API's address (endpoint or TULPAR_API), for example https://console.example:8444.")
		return
	}
	c, err := client.New(cfg)
	if err != nil {
		resp.Diagnostics.AddError("Cannot configure the Tulpar provider", err.Error())
		return
	}
	resp.ResourceData = c
	resp.DataSourceData = c
}

// pick is the setting given, else its environment variable.
func pick(v types.String, env string) string {
	if !v.IsNull() && v.ValueString() != "" {
		return v.ValueString()
	}
	return os.Getenv(env)
}

func (p *tulparProvider) Resources(_ context.Context) []func() resource.Resource {
	return resources
}

func (p *tulparProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	return dataSources
}

// resources and dataSources are filled by the files that define them (init).
var (
	resources   []func() resource.Resource
	dataSources []func() datasource.DataSource
)
