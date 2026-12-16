package templates

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"

	"github.com/sdrahn/custos/internal/admin"
)

// SetEventUnits sets the units the agent's event named event watches
// (on_unit_failure, CONTRACT.md §15) and applies the configuration, which
// rewrites the event's drop-ins. An event that is missing is added with
// prompt; one that is there keeps everything but its units. No units
// remove the event. The rest of agent.yaml, its comments included, stays
// as it is. It reports whether anything changed.
func SetEventUnits(a *admin.Admin, name, event string, units []string, prompt string) (bool, error) {
	cur, err := os.ReadFile(filepath.Join(a.AgentDir(name), "agent.yaml"))
	if err != nil {
		return false, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(cur, &doc); err != nil || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return false, fmt.Errorf("agent %s's agent.yaml is not a mapping: %v", name, err)
	}
	m := doc.Content[0]
	events := getKey(m, "events")
	if events != nil && events.Kind != yaml.SequenceNode {
		if events.Tag != "!!null" {
			return false, fmt.Errorf("agent %s: events is not a list", name)
		}
		events = nil
	}
	at := -1
	if events != nil {
		for i, e := range events.Content {
			if n := getKey(e, "name"); e.Kind == yaml.MappingNode && n != nil && n.Value == event {
				at = i
			}
		}
	}
	list := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle}
	for _, u := range units {
		list.Content = append(list.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: u})
	}
	str := func(v string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v} }
	switch {
	case len(units) == 0 && at < 0:
		return false, nil
	case len(units) == 0:
		events.Content = append(events.Content[:at], events.Content[at+1:]...)
		if len(events.Content) == 0 {
			setKey(m, "events", nil)
		}
	case at >= 0:
		setKey(events.Content[at], "on_unit_failure", list)
	default:
		e := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		e.Content = []*yaml.Node{str("name"), str(event), str("on_unit_failure"), list, str("prompt"), str(prompt)}
		if events == nil {
			events = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
			setKey(m, "events", events)
		}
		events.Content = append(events.Content, e)
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return false, err
	}
	if bytes.Equal(buf.Bytes(), cur) {
		return false, nil
	}
	return true, a.EditConfig(name, buf.Bytes())
}
