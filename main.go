// Copyright (c) Tulpar authors
// SPDX-License-Identifier: MPL-2.0

// The Terraform/OpenTofu provider of Tulpar VE: a site of Tulpar described as code through its integration API.
package main

import (
	"context"
	"flag"
	"log"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"

	"github.com/creator-kz/terraform-provider-tulpar/internal/provider"
)

// version is set by the release build: -ldflags "-X main.version=<version>".
var version = "dev"

func main() {
	var debug bool
	flag.BoolVar(&debug, "debug", false, "serve the provider for a debugger (delve)")
	flag.Parse()
	err := providerserver.Serve(context.Background(), provider.New(version), providerserver.ServeOpts{
		Address: "registry.terraform.io/creator-kz/tulpar",
		Debug:   debug,
	})
	if err != nil {
		log.Fatal(err.Error())
	}
}
