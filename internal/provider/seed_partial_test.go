// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

// TestSeedReadRefusesAPartialAnswer: a definition of configuration management read without the privilege `cm.run`
// comes without what the automation is made of (`partial`): the read says which privilege the application lacks
// instead of recording the part as the whole — which would plan the missing fields as a change at every run.
func TestSeedReadRefusesAPartialAnswer(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"name": "p1", "source": "inline", "enabled": true, "keep": 0, "partial": true}`))
	}))
	t.Cleanup(srv.Close)
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}),
		0o600); err != nil {
		t.Fatal(err)
	}
	c, err := client.New(client.Config{Endpoint: srv.URL, App: "ci", Secret: "s3cret", CAFile: ca, Retries: 1,
		UserAgent: "test/1"})
	if err != nil {
		t.Fatal(err)
	}
	var r *seedResource
	for _, f := range resources {
		if s, ok := f().(*seedResource); ok && s.typeName == "_jenkins_pipeline" {
			r = s
		}
	}
	if r == nil {
		t.Fatal("no tulpar_jenkins_pipeline")
	}
	r.c = c
	ctx := context.Background()
	var sch resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &sch)
	st := tfsdk.State{Schema: sch.Schema, Raw: tftypes.NewValue(sch.Schema.Type().TerraformType(ctx), nil)}
	var diags diag.Diagnostics
	r.read(ctx, "ci/p1", &st, nil, &diags)
	if !diags.HasError() || !strings.Contains(diags.Errors()[0].Detail(), "cm.run") {
		t.Fatalf("a partial answer read as the whole: %v", diags)
	}
}
