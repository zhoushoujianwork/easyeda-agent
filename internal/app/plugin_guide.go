package app

import (
	"encoding/json"
	"fmt"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"strings"
)

// Only walk registered commands. Never parse flags, run hooks or execute commands.
func commandGuide(root *cobra.Command, input string) (pluginObject, error) {
	var body map[string][]string
	if len(input) > 4096 || json.Unmarshal([]byte(input), &body) != nil || len(body) != 1 || len(body["commands"]) < 1 || len(body["commands"]) > pluginBatch {
		return nil, fmt.Errorf("expected commands: 1-8 command paths without flags")
	}
	items := []pluginObject{}
	status := "ok"
	for _, path := range body["commands"] {
		parts := strings.Fields(path)
		if len(parts) == 0 || len(parts) > 5 || len(path) > 100 {
			return nil, fmt.Errorf("invalid command path")
		}
		c := root
		matched := true
		for i, part := range parts {
			if i == 0 {
				switch part {
				case "pcb", "sch", "doc", "project", "health", "apply", "lib", "actions", "call":
				default:
					return nil, fmt.Errorf("unsupported command group %q", part)
				}
			}
			var next *cobra.Command
			for _, sub := range c.Commands() {
				if !sub.Hidden && sub.Name() == part {
					next = sub
					break
				}
			}
			if next == nil {
				matched = false
				status = "partial"
				break
			}
			c = next
		}
		row := pluginObject{"query": path, "matched": matched, "usage": c.UseLine(), "summary": c.Short}
		var children []string
		for _, sub := range c.Commands() {
			if !sub.Hidden && sub.IsAvailableCommand() {
				children = append(children, sub.Name())
			}
		}
		if len(children) > 0 {
			row["subcommands"] = children
		}
		flags := map[string]string{}
		c.LocalFlags().VisitAll(func(f *pflag.Flag) {
			if !f.Hidden && f.Name != "help" && f.Name != "window" && f.Name != "project" {
				flags["--"+f.Name] = f.Value.Type() + " " + f.Usage
			}
		})
		row["flags"] = flags
		items = append(items, row)
	}
	result := pluginObject{"status": status, "items": items}
	if b, err := json.Marshal(result); err != nil || len(b) > 60000 {
		return nil, fmt.Errorf("guide too large, request fewer commands")
	}
	return result, nil
}
