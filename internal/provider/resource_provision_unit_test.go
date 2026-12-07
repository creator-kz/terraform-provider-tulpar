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
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/creator-kz/terraform-provider-tulpar/internal/client"
)

// TestAServerNotApprovedIsGone: a server a person rejected in the console (or one never approved) is no longer the
// server the configuration approves, even with the node a person planned still named in it: the read drops it, and
// the next plan approves it again — never «no changes» while the installer refuses it.
func TestAServerNotApprovedIsGone(t *testing.T) {
	for _, state := range []string{"rejected", "discovered"} {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id": "aaaaaaaaaaaa", "state": "` + state + `", "serial": "S1", "macs": [], ` +
				`"node": "evi05", "ip": "10.10.0.15", "cluster": "c1", "site": "main"}`))
		}))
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
		r := &provisionServerResource{}
		r.c = c
		m := provisionServerModel{Serial: types.StringValue("S1"), ServerID: types.StringValue("aaaaaaaaaaaa"),
			Node: types.StringValue("evi05"), IP: types.StringValue("10.10.0.15")}
		var diags diag.Diagnostics
		if gone := r.read(context.Background(), &m, &diags); !gone || diags.HasError() {
			t.Errorf("a %s server read as the approved one: gone %v, %v", state, gone, diags)
		}
		srv.Close()
	}
}
