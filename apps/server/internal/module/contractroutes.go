package module

import (
	"context"
	"fmt"
)

// ContractRoutes answers, for a method and a request path, the contract path
// of the enabled module operation it matches ("/api/v1/invoices/{id}"), or ""
// when none does. It matches as Router does, without mounting anything. It is
// for naming a request the browser reports, whose path must not be recorded
// as it was sent (Kubernetes readiness KR24, KR27).
func ContractRoutes(deps Deps, mods ...Module) (func(method, path string) string, error) {
	routes := map[string][]*route{}
	for _, mod := range enabledModules(deps, mods) {
		doc, err := embedded.doc(context.Background(), mod.Name)
		if err != nil {
			return nil, fmt.Errorf("module: load %s contract: %w", mod.Name, err)
		}
		for path, item := range doc.Paths.Map() {
			for method := range item.Operations() {
				routes[method] = append(routes[method], &route{path: path, segments: splitSegments(path)})
			}
		}
	}
	return func(method, path string) string {
		if rt := match(routes[method], decodeSegments(path)); rt != nil {
			return rt.path
		}
		return ""
	}, nil
}
