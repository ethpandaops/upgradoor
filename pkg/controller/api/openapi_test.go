package api

import (
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/ethpandaops/upgradoor/pkg/controller/views"
)

const openAPISpecFile = "../../../api/openapi.yaml"

var openAPIMethods = []string{"get", "put", "post", "delete", "options", "head", "patch", "trace"}

var routeParam = regexp.MustCompile(`\{([^}:.]+)(?:\.\.\.|:[^}]*)?\}`)

func TestOpenAPIRouteCoverage(t *testing.T) {
	h := newHarness(t, func(o *Options) {
		o.Modules = views.Modules{Network: true, Teams: true}
		o.AuthProviderURL = "https://auth.example.com"
		o.Pprof = true
	})

	registered := make(map[string]bool, len(h.srv.patterns))

	for _, route := range h.srv.patterns {
		method, pattern, _ := strings.Cut(route, " ")
		if strings.HasPrefix(pattern, "/api/v1/") {
			registered[method+" "+routeParam.ReplaceAllString(pattern, "{$1}")] = true
		}
	}

	require.NotEmpty(t, registered)

	raw, err := os.ReadFile(openAPISpecFile)
	require.NoError(t, err)

	var spec struct {
		Paths map[string]map[string]any `yaml:"paths"`
	}

	require.NoError(t, yaml.Unmarshal(raw, &spec))

	documented := make(map[string]bool, len(registered))
	operationIDs := make(map[string]string, len(registered))

	for path, item := range spec.Paths {
		for method, op := range item {
			if !slices.Contains(openAPIMethods, method) {
				continue
			}

			route := strings.ToUpper(method) + " " + path
			documented[route] = true

			fields, _ := op.(map[string]any)
			id, _ := fields["operationId"].(string)

			switch other, dup := operationIDs[id]; {
			case id == "":
				t.Errorf("%s has no operationId: update api/openapi.yaml", route)
			case dup:
				t.Errorf("operationId %q is used by both %s and %s: update api/openapi.yaml", id, other, route)
			default:
				operationIDs[id] = route
			}
		}
	}

	for _, route := range slices.Sorted(maps.Keys(registered)) {
		if !documented[route] {
			t.Errorf("%s is registered but missing from the spec: update api/openapi.yaml", route)
		}
	}

	for _, route := range slices.Sorted(maps.Keys(documented)) {
		if !registered[route] {
			t.Errorf("%s is in the spec but no route registers it: update api/openapi.yaml", route)
		}
	}
}
