.PHONY: proto build test race vet catalog backend tui tidy

# One-time tools (needs internet):
#   go install google.golang.org/protobuf/cmd/protoc-gen-go@latest
#   go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@latest
#   and the protoc compiler: https://github.com/protocolbuffers/protobuf/releases
#
# Generates internal/catalogpb/catalog.pb.go and catalog_grpc.pb.go.
# Commit the generated files: the spec requires the stubs in the submission.
proto:
	mkdir -p internal/catalogpb
	protoc \
	  --proto_path=proto \
	  --go_out=internal/catalogpb --go_opt=paths=source_relative \
	  --go-grpc_out=internal/catalogpb --go-grpc_opt=paths=source_relative \
	  proto/catalog.proto

tidy:
	go mod tidy

build:
	go build ./...

vet:
	go vet ./...

test:
	go test ./...

# Race detector (needs cgo on some platforms; mention any limitation in the report)
race:
	go test -race ./...

# Run each program in its own terminal, in this order:
catalog:
	go run ./cmd/catalog

backend:
	go run ./cmd/backend

tui:
	go run ./cmd/tui
