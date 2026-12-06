package bazel

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
)

// QueryRule holds a rule label, kind, and string attributes from a Bazel query.
type QueryRule struct {
	Label  string   `json:"name"`
	Kind   string   `json:"ruleClass"`
	Inputs []string `json:"ruleInput"`
	Attrs  []struct {
		Name  string `json:"name"`
		Value string `json:"stringValue"`
	} `json:"attribute"`
}

// StringAttr returns the string value of name, or an empty string if none is set.
func (r QueryRule) StringAttr(name string) string {
	for _, attr := range r.Attrs {
		if attr.Name == name {
			return attr.Value
		}
	}
	return ""
}

// QueryRules executes a Bazel query expression and returns the rule targets
// in result order.
func (w *Workspace) QueryRules(ctx context.Context, query string) ([]QueryRule, error) {
	return w.queryRules(ctx, query)
}

func (w *Workspace) queryRules(ctx context.Context, query string, flags ...string) ([]QueryRule, error) {
	args := []string{"query", "--noshow_progress", "--output=streamed_jsonproto"}
	args = append(args, flags...)
	output, err := w.Run(ctx, nil, append(args, query)...)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(output))
	var rules []QueryRule
	for {
		var result struct {
			Rule *QueryRule `json:"rule"`
		}
		if err := decoder.Decode(&result); err != nil {
			if err == io.EOF {
				return rules, nil
			}
			return nil, fmt.Errorf("decode Bazel query: %w", err)
		}
		if result.Rule != nil {
			rules = append(rules, *result.Rule)
		}
	}
}
