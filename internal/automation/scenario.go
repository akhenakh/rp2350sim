package automation

import "strings"

// Scenario is a named step list defined in boards.yaml.
type Scenario struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
	Steps       []Step `yaml:"steps"`
}

// FindScenario returns the named scenario, or every name when id is empty.
func FindScenario(scenarios []Scenario, name string) (*Scenario, error) {
	var names []string
	for i := range scenarios {
		if scenarios[i].Name == name {
			return &scenarios[i], nil
		}
		names = append(names, scenarios[i].Name)
	}
	return nil, &ScenarioNotFound{Name: name, Have: names}
}

// ScenarioNotFound reports an unknown scenario and the available names.
type ScenarioNotFound struct {
	Name string
	Have []string
}

func (e *ScenarioNotFound) Error() string {
	if len(e.Have) == 0 {
		return "board defines no scenarios"
	}
	return "unknown scenario \"" + e.Name + "\" (have " + joinNames(e.Have) + ")"
}

func joinNames(names []string) string {
	var out strings.Builder
	for i, n := range names {
		if i > 0 {
			out.WriteString(", ")
		}
		out.WriteString(n)
	}
	return out.String()
}
