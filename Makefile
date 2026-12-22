$(VERBOSE).SILENT:
# Generation and verification share the same output tree.
.NOTPARALLEL:
all: install test
############################# Main targets #############################
# Install everything, update submodule, and compile proto files.
install: grpc-install mockgen-install goimports-install update-proto

# Compile Go proto files (stable + draft twins, proxies, and mocks).
.PHONY: proto-go
proto-go: http-api-docs go-grpc copy-helpers goimports proxy grpc-mock

# Compile all proto and Nexus artifacts.
.PHONY: proto
proto: proto-go nexus-gen system-nexus

# Update submodule and compile proto files.
update-proto: update-proto-submodule proto gomodtidy
########################################################################

##### Variables ######
ifndef GOPATH
GOPATH := $(shell go env GOPATH)
endif

GOBIN := $(if $(shell go env GOBIN),$(shell go env GOBIN),$(GOPATH)/bin)
PATH := $(GOBIN):$(PATH)

COLOR := "\e[1;36m%s\e[0m\n"

PINNED_DEPENDENCIES := \

PROTO_ROOT := proto/api
PROTO_OUT := .
OAPI_ROOT := $(PROTO_ROOT)/openapi
OAPI_OUT := temporalproto/openapi

BUILD_TAGS ?= protolegacy

GENERATED_PROTO_FILES = -type f \
	\( -name "*.pb.go" -o -name "*.pb.gw.go" -o -name "*.mock.go" \) \
	-not -path "./cmd/protoc-gen-go-helpers/testprotos/*" \
	-not -path "./internal/protojson/testprotos/*" \
	-not -path "./workflowservice/v1/workflowservicenexus/*" \
	-not -path "./proto/*" \
	-not -path "./.tmp.*/*"

$(PROTO_OUT):
	mkdir $(PROTO_OUT)

##### git submodule for proto files #####
update-proto-submodule:
	printf $(COLOR) "Update proto-submodule..."
	git -c protocol.file.allow=always submodule update --init --force --remote $(PROTO_ROOT)

NEXUS_SCHEMA_ROOT := $(PROTO_ROOT)/nexus
NEXUS_PROTO_OUT := workflowservice/v1/workflowservicenexus
NEXUS_WIT_OUT := systemnexus

##### Compile proto files for go #####
nexus-gen:
	printf $(COLOR) "Generate nexus service definitions..."
	mkdir -p $(NEXUS_PROTO_OUT)
	cd $(NEXUS_SCHEMA_ROOT) && nexus-rpc-gen \
		--lang go \
		--package workflowservicenexus \
		--out-file $(CURDIR)/$(NEXUS_PROTO_OUT)/service_nexus.pb.go \
		temporal-proto-models-nexusrpc.yaml

.PHONY: system-nexus
system-nexus:
	printf $(COLOR) "Update system-nexus WIT files..."
	rm -rf $(NEXUS_WIT_OUT)
	mkdir -p "$(NEXUS_WIT_OUT)/workflowservice/v1"
	cp "$(NEXUS_SCHEMA_ROOT)/workflow-service.wit" "$(NEXUS_WIT_OUT)/workflowservice/v1/"
	mkdir -p "$(NEXUS_WIT_OUT)/notificationservice/v1"
	cp "$(NEXUS_SCHEMA_ROOT)/notification-service.wit" "$(NEXUS_WIT_OUT)/notificationservice/v1/"
	cp -R $(NEXUS_SCHEMA_ROOT)/deps $(NEXUS_WIT_OUT)/

# Only install helpers when their source has changed
HELPER_FILES = $(shell find ./cmd/protoc-gen-go-helpers)
.go-helpers-installed: $(HELPER_FILES)
	printf $(COLOR) "Installing protoc-gen-go-helpers plugin"
	@go install ./cmd/protoc-gen-go-helpers
	@touch $@

.PHONY: go-grpc
go-grpc: .go-helpers-installed $(PROTO_OUT)
	printf $(COLOR) "Compile for go-gRPC..."
	@set -eu; \
	tmp=$$(mktemp -d "$(CURDIR)/.tmp.XXXXXX"); \
	trap 'rm -rf "$$tmp"' EXIT; \
	mkdir -p "$$tmp/stable" "$$tmp/draft"; \
	go run ./cmd/protogen \
		--root=$(PROTO_ROOT)/temporal/api \
		-I=$(PROTO_ROOT) \
		--output="$$tmp/stable" \
		-p go-grpc_out=paths=source_relative:"$$tmp/stable" \
		-p grpc-gateway_out=allow_patch_feature=false,paths=source_relative:"$$tmp/stable" \
		-p go-helpers_out=paths=source_relative:"$$tmp/stable"; \
	go run ./cmd/protogen \
		--root=$(PROTO_ROOT)/temporal/api_next \
		-I=$(PROTO_ROOT) \
		--output="$$tmp/draft" \
		-p go-grpc_out=paths=source_relative:"$$tmp/draft" \
		-p grpc-gateway_out=allow_patch_feature=false,paths=source_relative:"$$tmp/draft" \
		-p go-helpers_out=paths=source_relative,draft_omission=true:"$$tmp/draft"; \
	$(MAKE) clean; \
	go run ./cmd/prototag apply \
		--stable "$$tmp/stable/temporal/api" \
		--draft "$$tmp/draft/temporal/api_next" \
		--out "$(PROTO_OUT)"

.PHONY: http-api-docs
http-api-docs:
	go run cmd/encode-openapi-spec/main.go \
		-v2=$(OAPI_ROOT)/openapiv2.json \
		-v2-out=$(OAPI_OUT)/openapiv2.go \
		-v3=$(OAPI_ROOT)/openapiv3.yaml \
		-v3-out=$(OAPI_OUT)/openapiv3.go

# Copy the payload helpers
copy-helpers:
	chmod +w $(PROTO_OUT)/common/v1/payload_json.go 2>/dev/null || true
	cp $(PROTO_OUT)/internal/temporalcommonv1/payload_json.go $(PROTO_OUT)/common/v1/
	chmod -w $(PROTO_OUT)/common/v1/payload_json.go

.PHONY: grpc-mock
grpc-mock:
	printf $(COLOR) "Generate gRPC mocks..."
	@set -eu; \
	tmp=$$(mktemp -d "$(CURDIR)/.tmp.XXXXXX"); \
	trap 'rm -rf "$$tmp"' EXIT; \
	mkdir -p "$$tmp/stable/operatorservicemock/v1" "$$tmp/stable/workflowservicemock/v1" \
		"$$tmp/draft/operatorservicemock/v1" "$$tmp/draft/workflowservicemock/v1"; \
	mockgen -package operatorservicemock -source operatorservice/v1/service_grpc.pb.go -destination "$$tmp/stable/operatorservicemock/v1/service_grpc.pb.mock.go"; \
	mockgen -package workflowservicemock -source workflowservice/v1/service_grpc.pb.go -destination "$$tmp/stable/workflowservicemock/v1/service_grpc.pb.mock.go"; \
	go run ./cmd/mockgen-fix OperatorService "$$tmp/stable/operatorservicemock/v1/service_grpc.pb.mock.go"; \
	go run ./cmd/mockgen-fix WorkflowService "$$tmp/stable/workflowservicemock/v1/service_grpc.pb.mock.go"; \
	mockgen -package operatorservicemock -source operatorservice/v1/service_grpc_draft.pb.go -destination "$$tmp/draft/operatorservicemock/v1/service_grpc.pb.mock.go"; \
	mockgen -package workflowservicemock -source workflowservice/v1/service_grpc_draft.pb.go -destination "$$tmp/draft/workflowservicemock/v1/service_grpc.pb.mock.go"; \
	go run ./cmd/mockgen-fix OperatorService "$$tmp/draft/operatorservicemock/v1/service_grpc.pb.mock.go"; \
	go run ./cmd/mockgen-fix WorkflowService "$$tmp/draft/workflowservicemock/v1/service_grpc.pb.mock.go"; \
	goimports -w "$$tmp/stable" "$$tmp/draft"; \
	go run ./cmd/prototag apply --stable "$$tmp/stable" --draft "$$tmp/draft" --out "$(PROTO_OUT)"

define run_proxy_prototag
set -eu; \
tmp=$$(mktemp -d "$(CURDIR)/.tmp.XXXXXX"); \
trap 'rm -rf "$$tmp"' EXIT; \
mkdir -p "$$tmp/stable/proxy" "$$tmp/draft/proxy"; \
go run ./cmd/protogen \
	--root=$(PROTO_ROOT)/temporal/api_next \
	-I=$(PROTO_ROOT) \
	--output="$$tmp" \
	--no-rewrite-enum-const \
	--no-rewrite-enum-string \
	--no-strip-version \
	--output-descriptor="$$tmp/descriptor_set_draft.pb"; \
(cd ./cmd/proxygenerator && go run ./ -descriptorPath="$(CURDIR)/descriptor_set.pb" -outDir="$$tmp/stable/proxy"); \
(cd ./cmd/proxygenerator && go run ./ -tags=temporal_draft_unstable -descriptorPath="$$tmp/descriptor_set_draft.pb" -outDir="$$tmp/draft/proxy"); \
go run ./cmd/prototag $(1) --stable "$$tmp/stable/proxy" --draft "$$tmp/draft/proxy" --out proxy
endef

.PHONY: proxy
proxy: gen-proto-desc
	printf $(COLOR) "Generate proxy code..."
	@$(call run_proxy_prototag,apply)

goimports:
	printf $(COLOR) "Run goimports..."
	find $(PROTO_OUT) $(GENERATED_PROTO_FILES) -exec goimports -w {} +

gen-proto-desc:
	printf $(COLOR) "Generating proto descriptors..."
	go run ./cmd/protogen \
		--root=$(PROTO_ROOT)/temporal/api \
		-I=$(PROTO_ROOT) \
		--output=$(PROTO_OUT) \
		--exclude=internal \
		--no-rewrite-enum-const \
		--no-rewrite-enum-string \
		--no-strip-version \
		--output-descriptor=$(PROTO_OUT)/descriptor_set.pb

##### Plugins & tools #####
.PHONY: go-plugins-install
go-plugins-install:
	@printf $(COLOR) "Install/update go proto plugins..."
	@go -C build install google.golang.org/protobuf/cmd/protoc-gen-go
	@go -C build install google.golang.org/grpc/cmd/protoc-gen-go-grpc
	@go -C build install github.com/grpc-ecosystem/grpc-gateway/v2/protoc-gen-grpc-gateway

grpc-install: go-plugins-install nexus-rpc-gen-install

NEXUS_RPC_GEN_CACHE := $(HOME)/.cache/nexus-rpc-gen

.PHONY: nexus-rpc-gen-install
nexus-rpc-gen-install:
	@printf $(COLOR) "Install nexus-rpc-gen from main..."
	@rm -rf $(NEXUS_RPC_GEN_CACHE)
	@git clone --depth 1 https://github.com/nexus-rpc/nexus-rpc-gen.git $(NEXUS_RPC_GEN_CACHE)
	@cd $(NEXUS_RPC_GEN_CACHE)/src && pnpm install --ignore-scripts && pnpm run build
	@chmod +x $(NEXUS_RPC_GEN_CACHE)/src/packages/nexus-rpc-gen/dist/index.js
	@cd $(NEXUS_RPC_GEN_CACHE)/src/packages/nexus-rpc-gen && pnpm add --global .

mockgen-install:
	printf $(COLOR) "Install/update mockgen..."
	go -C build install github.com/golang/mock/mockgen

goimports-install:
	printf $(COLOR) "Install/update goimports..."
	go -C build install golang.org/x/tools/cmd/goimports

##### go.mod #####
update-dependencies:
	printf $(COLOR) "Update go dependencies..."
	go get -u -t $(PINNED_DEPENDENCIES) ./...

gomodtidy:
	printf $(COLOR) "go mod tidy..."
	go mod tidy

##### Test #####

.PHONY: helper-test-protos
helper-test-protos:
	@set -eu; tools_dir=$$(mktemp -d); trap 'rm -rf "$$tools_dir"' EXIT; \
	GOBIN="$$tools_dir" go -C build install google.golang.org/protobuf/cmd/protoc-gen-go; \
	go build -o "$$tools_dir/protoc-gen-go-helpers" ./cmd/protoc-gen-go-helpers; \
	find cmd/protoc-gen-go-helpers/testprotos/draft -name '*.draft.pb.go' -delete; \
	PATH="$$tools_dir:$(PATH)" go run ./cmd/protogen \
		--root=cmd/protoc-gen-go-helpers/testprotos/draft \
		--output=cmd/protoc-gen-go-helpers/testprotos/draft \
		--no-rewrite-enum-const \
		--no-rewrite-enum-string \
		-p go-helpers_out=paths=source_relative,draft_omission=true:cmd/protoc-gen-go-helpers/testprotos/draft

# We need to ensure protos are up to date to test our UTF-8 post-processing
test: copy-helpers
	go test -race -tags $(BUILD_TAGS) ./...
	go -C cmd/proxygenerator test ./...

##### Check #####

.PHONY: generatorcheck
generatorcheck:
	printf $(COLOR) "Check generated code is not stale..."
	@$(call run_proxy_prototag,verify)

check: generatorcheck

##### Clean #####
.PHONY: clean
clean:
	printf $(COLOR) "Deleting generated go files..."
	find $(PROTO_OUT) $(GENERATED_PROTO_FILES) -delete
	rm -f proxy/*_draft.go
