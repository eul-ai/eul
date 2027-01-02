package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"time"

	"github.com/eul-ai/eul/mcp"
)

var providerToolName = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

type mcpCatalog struct {
	configured bool
	warnings   []string
	tools      []mcpTool
}

type mcpTool struct {
	name   string
	remote mcp.Tool
	review bool
}

type mcpServer struct {
	URL      string `json:"url"`
	Review   bool   `json:"review"`
	tools    []mcp.Tool
	warnings []string
}

func (launcher *launcher) loadMCP(ctx context.Context) (mcpCatalog, error) {
	data, err := os.ReadFile(filepath.Join(launcher.home, "mcp.json"))
	if errors.Is(err, os.ErrNotExist) {
		return mcpCatalog{}, nil
	}
	var config struct {
		Servers map[string]json.RawMessage `json:"servers"`
	}
	if err == nil {
		err = json.Unmarshal(data, &config)
	}
	if err != nil {
		return mcpCatalog{warnings: []string{"mcp.json: " + err.Error()}}, nil
	}
	if len(config.Servers) == 0 {
		return mcpCatalog{}, nil
	}

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()
	listing, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	names := slices.Sorted(maps.Keys(config.Servers))
	servers := make([]mcpServer, len(names))
	var group sync.WaitGroup
	for i, alias := range names {
		group.Go(func() {
			servers[i] = launcher.listMCPServer(listing, alias, config.Servers[alias])
		})
	}
	group.Wait()
	if err := ctx.Err(); err != nil {
		return mcpCatalog{}, err
	}

	catalog := mcpCatalog{configured: true}
	seen := make(map[string]bool)
	for i, server := range servers {
		for _, warning := range server.warnings {
			catalog.warnings = append(catalog.warnings, fmt.Sprintf("MCP %s: %s", names[i], warning))
		}
		for _, remote := range server.tools {
			name := names[i] + "__" + remote.Name
			if remote.Name == "" || !providerToolName.MatchString(name) || seen[name] {
				catalog.warnings = append(catalog.warnings, fmt.Sprintf("MCP: skipped invalid or duplicate tool name %q", name))
				continue
			}
			seen[name] = true
			catalog.tools = append(catalog.tools, mcpTool{name: name, remote: remote, review: server.Review})
		}
	}
	return catalog, nil
}

func (launcher *launcher) listMCPServer(ctx context.Context, alias string, data json.RawMessage) mcpServer {
	if !providerToolName.MatchString(alias) {
		return mcpServer{warnings: []string{"invalid server alias"}}
	}

	var server mcpServer
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&server); err != nil {
		return mcpServer{warnings: []string{err.Error()}}
	}

	tools, warnings, err := mcp.ListTools(ctx, launcher.mcpHTTP, server.URL)
	if err != nil {
		return mcpServer{warnings: []string{err.Error()}}
	}
	server.tools, server.warnings = tools, warnings
	return server
}
