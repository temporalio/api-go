# Temporal gRPC API and proto files compiled for Go

Generated Go files from Temporal [api](https://github.com/temporalio/api) repository.

_Note that any changes merged to [api](https://github.com/temporalio/api) will automatically trigger a [GitHub workflow](https://github.com/temporalio/api-go/blob/main/.github/workflows/update-proto.yml) that recompiles the proto files and commits the results to main._

## How to use

To install in your project run:
```
go get go.temporal.io/api
```

## Rebuild

Run `make` once to install all plugins and tools (`protoc` and `go` must be installed manually).

Run `make update-proto` to update the `proto/api` submodule and recompile proto files. The `proto/api-cloud` submodule
must be updated manually.

## Lint and format

Onelint is internal until it is published. If you have access to the onelint repository, run
`mise install`, then use `make lint` to check Go code or `make fmt` to format it.
Both targets default to `mise exec -- onelint`, which also puts the pinned `golangci-lint` on PATH.
Proto regeneration uses the pinned `goimports` tool from `build/go.mod` to format generated Go files.

## License

MIT License, please see [LICENSE](LICENSE) for details.
