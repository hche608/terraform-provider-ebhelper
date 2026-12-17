HOSTNAME=registry.terraform.io
NAMESPACE=hche608
NAME=ebhelper
BINARY=terraform-provider-${NAME}
VERSION=0.2.0
OS_ARCH=$(shell go env GOOS)_$(shell go env GOARCH)

default: build

build:
	go build -o ${BINARY}

install: build
	mkdir -p ~/.terraform.d/plugins/${HOSTNAME}/${NAMESPACE}/${NAME}/${VERSION}/${OS_ARCH}
	cp ${BINARY} ~/.terraform.d/plugins/${HOSTNAME}/${NAMESPACE}/${NAME}/${VERSION}/${OS_ARCH}/

test:
	go test -race ./... -count=1

testacc:
	TF_ACC=1 go test -p 1 ./... -count=1 -v -run TestAcc -timeout 45m

docs:
	go generate ./...

docs-validate:
	go run github.com/hashicorp/terraform-plugin-docs/cmd/tfplugindocs validate --provider-name ebhelper

clean:
	rm -f ${BINARY}

.PHONY: build install test testacc docs docs-validate clean
