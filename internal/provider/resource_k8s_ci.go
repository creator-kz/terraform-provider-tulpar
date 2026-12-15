// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

// The CI/CD settings of the site's Kubernetes cluster (Tulpar 1.58, the capability «k8s»): the GitLab runner's pods and
// the jobs each runs at once, a job's CPU and memory, the runner's tags, the image builds (BuildKit without root,
// reached over mTLS) and the pipelines' registry — one object a site, `components.devops.ci` of the seed, applied by
// the CI/CD part of the DevOps job (the provider waits for it). The pipelines' variables are named, never read: their
// values stay in GitLab and Kubernetes.

const k8sCINeeds = " Needs Tulpar 1.58.0+ and the licence's function «k8s»."

// k8sCITagRE: a tag of the runner as the site keeps it (tulpar.config.ci.TAG_RE).
var k8sCITagRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// k8sCIDefaults: the site's defaults (tulpar.config.ci.DEFAULTS) — what destroying the resource gives back.
var k8sCIDefaults = map[string]any{"runners": 1, "concurrent": 4, "cpu_request_m": 250, "cpu_limit_m": 2000,
	"memory_request_mb": 256, "memory_limit_mb": 2048, "tags": []string{}, "run_untagged": true, "image_builds": true,
	"registry": "auto"}

// k8sCINumbers: the whole-number settings, their limits and what they are.
var k8sCINumbers = []struct {
	name   string
	lo, hi int64
	desc   string
}{
	{"runners", 1, 10, "The runner's pods (each takes jobs by itself), 1–10."},
	{"concurrent", 1, 50, "The jobs a runner's pod runs at once, 1–50."},
	{"cpu_request_m", 50, 64000, "A job's CPU request, millicores (what the scheduler reserves on a node), 50–64000."},
	{"cpu_limit_m", 50, 64000, "A job's CPU limit, millicores (not below the request), 50–64000."},
	{"memory_request_mb", 64, 262144, "A job's memory request, MiB, 64–262144."},
	{"memory_limit_mb", 64, 262144, "A job's memory limit, MiB (not below the request), 64–262144."},
}

func init() {
	resources = append(resources, func() resource.Resource { return &k8sCIResource{base: needing("k8s", "k8s.ci")} })
}

// k8sCIResource is the CI/CD settings of the cluster (one object a site).
type k8sCIResource struct{ base }

var (
	_ resource.ResourceWithImportState    = &k8sCIResource{}
	_ resource.ResourceWithValidateConfig = &k8sCIResource{}
)

type k8sCIModel struct {
	ID               types.String `tfsdk:"id"`
	Runners          types.Int64  `tfsdk:"runners"`
	Concurrent       types.Int64  `tfsdk:"concurrent"`
	CPURequestM      types.Int64  `tfsdk:"cpu_request_m"`
	CPULimitM        types.Int64  `tfsdk:"cpu_limit_m"`
	MemoryRequestMB  types.Int64  `tfsdk:"memory_request_mb"`
	MemoryLimitMB    types.Int64  `tfsdk:"memory_limit_mb"`
	Tags             types.List   `tfsdk:"tags"`
	RunUntagged      types.Bool   `tfsdk:"run_untagged"`
	ImageBuilds      types.Bool   `tfsdk:"image_builds"`
	Registry         types.String `tfsdk:"registry"`
	Enabled          types.Bool   `tfsdk:"enabled"`
	HarborDeployed   types.Bool   `tfsdk:"harbor_deployed"`
	RegistryResolved types.String `tfsdk:"registry_resolved"`
	Variables        types.List   `tfsdk:"variables"`
}

func (r *k8sCIResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_k8s_ci"
}

func (r *k8sCIResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attrs := map[string]schema.Attribute{
		"id": schema.StringAttribute{Computed: true, PlanModifiers: keepID, MarkdownDescription: "`ci`."},
		"tags": schema.ListAttribute{ElementType: types.StringType, Optional: true, Computed: true,
			MarkdownDescription: "The runner's tags, up to 20, each once: Latin letters, digits, `.`, `_` and `-`, up " +
				"to 64, a letter or a digit first; `[]` — none.",
			Validators: []validator.List{listvalidator.SizeAtMost(20), listvalidator.UniqueValues(),
				listvalidator.ValueStringsAre(stringvalidator.RegexMatches(k8sCITagRE,
					"must be Latin letters, digits, . _ and -, up to 64, a letter or a digit first"))}},
		"run_untagged": schema.BoolAttribute{Optional: true, Computed: true,
			MarkdownDescription: "The runner takes jobs without tags too (`true`); `false` needs tags."},
		"image_builds": schema.BoolAttribute{Optional: true, Computed: true,
			MarkdownDescription: "Image builds: BuildKit without root rights, the jobs reach it over mTLS (`true`)."},
		"registry": schema.StringAttribute{Optional: true, Computed: true,
			MarkdownDescription: "The pipelines' registry: `auto` (Harbor when it is deployed, GitLab's otherwise), " +
				"`gitlab` or `harbor` (needs Harbor deployed: on, on an amd64 site).",
			Validators: []validator.String{stringvalidator.OneOf("auto", "gitlab", "harbor")}},
		"enabled": schema.BoolAttribute{Computed: true,
			MarkdownDescription: "There is a runner to take jobs: GitLab and its runner on in the cluster's parameters."},
		"harbor_deployed": schema.BoolAttribute{Computed: true,
			MarkdownDescription: "Harbor can be the pipelines' registry."},
		"registry_resolved": schema.StringAttribute{Computed: true,
			MarkdownDescription: "The registry the pipelines get: `gitlab` or `harbor`."},
		"variables": schema.ListAttribute{ElementType: types.StringType, Computed: true,
			MarkdownDescription: "The names of the GitLab instance variables the platform sets (their values are " +
				"never read): `BUILDKIT_*` with the image builds, `TULPAR_REGISTRY*`."},
	}
	for _, n := range k8sCINumbers {
		attrs[n.name] = schema.Int64Attribute{Optional: true, Computed: true, MarkdownDescription: n.desc,
			Validators: []validator.Int64{int64validator.Between(n.lo, n.hi)}}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "The CI/CD settings of the Kubernetes cluster — one object a site: the GitLab runner, " +
			"the image builds and the pipelines' registry, applied by the CI/CD part of the DevOps job (GitLab is not " +
			"recreated); without a deployed cluster or with GitLab off they wait in the seed. What the configuration " +
			"leaves out stays as it acts. Destroying the resource gives the site its defaults back." + k8sCINeeds,
		Attributes: attrs,
	}
}

// ValidateConfig: what the site would refuse, said at plan — a limit below its request, no tags without untagged jobs.
func (r *k8sCIResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest,
	resp *resource.ValidateConfigResponse) {
	var m k8sCIModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	for _, p := range []struct {
		limit, request types.Int64
		name, what     string
	}{{m.CPULimitM, m.CPURequestM, "cpu_limit_m", "CPU"}, {m.MemoryLimitMB, m.MemoryRequestMB, "memory_limit_mb",
		"memory"}} {
		if known(p.limit) && known(p.request) && p.limit.ValueInt64() < p.request.ValueInt64() {
			resp.Diagnostics.AddAttributeError(path.Root(p.name), "A limit below its request",
				fmt.Sprintf("A job's %s limit (%d) is below its request (%d).", p.what, p.limit.ValueInt64(),
					p.request.ValueInt64()))
		}
	}
	if known(m.RunUntagged) && !m.RunUntagged.ValueBool() && known(m.Tags) && len(m.Tags.Elements()) == 0 {
		resp.Diagnostics.AddAttributeError(path.Root("run_untagged"), "No job to take",
			"run_untagged = false with no tags: the runner would take no job — give tags or take untagged jobs.")
	}
	if known(m.RunUntagged) && !m.RunUntagged.ValueBool() && m.Tags.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("tags"), "No job to take",
			"run_untagged = false needs the runner's tags here (no tags: the runner would take no job).")
	}
}

// siteCI is what GET /k8s/ci gives.
type siteCI struct {
	Runners          int64    `json:"runners"`
	Concurrent       int64    `json:"concurrent"`
	CPURequestM      int64    `json:"cpu_request_m"`
	CPULimitM        int64    `json:"cpu_limit_m"`
	MemoryRequestMB  int64    `json:"memory_request_mb"`
	MemoryLimitMB    int64    `json:"memory_limit_mb"`
	Tags             []string `json:"tags"`
	RunUntagged      bool     `json:"run_untagged"`
	ImageBuilds      bool     `json:"image_builds"`
	Registry         string   `json:"registry"`
	Enabled          bool     `json:"enabled"`
	HarborDeployed   bool     `json:"harbor_deployed"`
	RegistryResolved *string  `json:"registry_resolved"`
	Variables        []string `json:"variables"`
}

func stringList(items []string) types.List {
	vals := make([]attr.Value, 0, len(items))
	for _, s := range items {
		vals = append(vals, types.StringValue(s))
	}
	return types.ListValueMust(types.StringType, vals)
}

func (r *k8sCIResource) read(ctx context.Context, m *k8sCIModel, p private, diags *diag.Diagnostics) {
	resp, err := r.c.Do(ctx, client.Request{Path: "/k8s/ci"})
	if err != nil {
		if client.IsNotFound(err) {
			diags.AddError("Cannot read the CI/CD settings", "the site has no CI/CD settings (Tulpar 1.58.0 or later)")
			return
		}
		fail(diags, "Cannot read the CI/CD settings", err)
		return
	}
	var got siteCI
	if err := resp.JSON(&got); err != nil {
		diags.AddError("Cannot read the CI/CD settings", err.Error())
		return
	}
	m.ID = types.StringValue("ci")
	m.Runners, m.Concurrent = types.Int64Value(got.Runners), types.Int64Value(got.Concurrent)
	m.CPURequestM, m.CPULimitM = types.Int64Value(got.CPURequestM), types.Int64Value(got.CPULimitM)
	m.MemoryRequestMB, m.MemoryLimitMB = types.Int64Value(got.MemoryRequestMB), types.Int64Value(got.MemoryLimitMB)
	m.Tags, m.Variables = stringList(got.Tags), stringList(got.Variables)
	m.RunUntagged, m.ImageBuilds = types.BoolValue(got.RunUntagged), types.BoolValue(got.ImageBuilds)
	m.Registry, m.Enabled = types.StringValue(got.Registry), types.BoolValue(got.Enabled)
	m.HarborDeployed = types.BoolValue(got.HarborDeployed)
	m.RegistryResolved = types.StringNull()
	if got.RegistryResolved != nil {
		m.RegistryResolved = types.StringValue(*got.RegistryResolved)
	}
	keepETag(ctx, p, resp.ETag, diags)
}

// body is what the configuration names (known values); the site keeps the rest.
func (r *k8sCIResource) body(ctx context.Context, m k8sCIModel, diags *diag.Diagnostics) map[string]any {
	body := map[string]any{}
	for name, v := range map[string]types.Int64{"runners": m.Runners, "concurrent": m.Concurrent,
		"cpu_request_m": m.CPURequestM, "cpu_limit_m": m.CPULimitM, "memory_request_mb": m.MemoryRequestMB,
		"memory_limit_mb": m.MemoryLimitMB} {
		if known(v) {
			body[name] = v.ValueInt64()
		}
	}
	if known(m.Tags) {
		tags := []string{}
		diags.Append(m.Tags.ElementsAs(ctx, &tags, false)...)
		body["tags"] = tags
	}
	for name, v := range map[string]types.Bool{"run_untagged": m.RunUntagged, "image_builds": m.ImageBuilds} {
		if known(v) {
			body[name] = v.ValueBool()
		}
	}
	if known(m.Registry) {
		body["registry"] = m.Registry.ValueString()
	}
	return body
}

// put sends body (nothing named — nothing sent) and waits for the CI/CD part's job.
func (r *k8sCIResource) put(ctx context.Context, body map[string]any, etag string, diags *diag.Diagnostics) {
	if len(body) == 0 || diags.HasError() {
		return
	}
	if _, _, err := r.c.Change(ctx, client.Request{Method: "PUT", Path: "/k8s/ci", Body: body,
		IfMatch: etag}); err != nil {
		fail(diags, "Cannot set the CI/CD settings", err)
	}
}

func (r *k8sCIResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan k8sCIModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	probe := plan
	r.read(ctx, &probe, resp.Private, &resp.Diagnostics)
	r.put(ctx, r.body(ctx, plan, &resp.Diagnostics), etagOf(ctx, resp.Private), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	m := plan
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *k8sCIResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m k8sCIModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func (r *k8sCIResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan k8sCIModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	r.put(ctx, r.body(ctx, plan, &resp.Diagnostics), etagOf(ctx, req.Private), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	m := plan
	r.read(ctx, &m, resp.Private, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

// Delete gives the site its defaults back.
func (r *k8sCIResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	if !r.ready(ctx, &resp.Diagnostics) {
		return
	}
	r.put(ctx, k8sCIDefaults, etagOf(ctx, req.Private), &resp.Diagnostics)
}

func (r *k8sCIResource) ImportState(ctx context.Context, req resource.ImportStateRequest,
	resp *resource.ImportStateResponse) {
	if req.ID != "ci" {
		resp.Diagnostics.AddError("Bad import id", "the CI/CD settings are one object: import them as «ci»")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), "ci")...)
}
