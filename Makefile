# Build the harness and its bundled tools.
#
#   make          build bin/harness and populate harness/tools/
#   make harness  build bin/harness only
#   make tools    build each tool and copy its JSON manifest into harness/tools/
#   make test     run the Go test suite
#   make clean    remove generated binaries and manifests

GO        ?= go
HARNESS   := bin/harness
TOOLS_DIR := harness/tools

# One directory per tool: tools-src/<name>/main.go + tools-src/<name>/<name>.json.
TOOLS      := $(notdir $(patsubst %/main.go,%,$(wildcard tools-src/*/main.go)))
TOOL_BINS  := $(addprefix $(TOOLS_DIR)/,$(TOOLS))
TOOL_JSONS := $(addprefix $(TOOLS_DIR)/,$(addsuffix .json,$(TOOLS)))

.PHONY: all harness tools test clean

all: harness tools

harness:
	@mkdir -p $(dir $(HARNESS))
	$(GO) build -trimpath -o $(HARNESS) .

# Copy, don't move: tools-src/ stays the source of truth across rebuilds.
tools: $(TOOL_BINS)
	@mkdir -p $(TOOLS_DIR)
	cp tools-src/*/*.json $(TOOLS_DIR)/

$(TOOLS_DIR):
	@mkdir -p $@

$(TOOL_BINS): $(TOOLS_DIR)/%: tools-src/%/main.go | $(TOOLS_DIR)
	$(GO) build -trimpath -o $@ ./tools-src/$*

test:
	$(GO) test ./...

clean:
	rm -f $(HARNESS) $(TOOL_BINS) $(TOOL_JSONS)
