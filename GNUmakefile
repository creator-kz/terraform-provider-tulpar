default: build

build:
	go build -trimpath ./...

test:
	go test -count=1 ./...

testacc:
	TF_ACC=1 go test -count=1 -timeout 60m ./internal/provider

lint:
	go vet ./...
	go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...

docs:
	go run github.com/hashicorp/terraform-plugin-docs/cmd/tfplugindocs@v0.25.0 generate --provider-name tulpar

docs-check: docs
	git diff --exit-code -- docs

.PHONY: default build test testacc lint docs docs-check
