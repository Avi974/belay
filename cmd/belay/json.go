package main

import (
	"encoding/json"
	"io"

	"github.com/sfrieds3/belay/internal/apply"
	"github.com/sfrieds3/belay/internal/plan"
)

type jsonAction struct {
	Type   plan.ActionType `json:"type"`
	Target string          `json:"target"`
	Source string          `json:"source"`
	Detail string          `json:"detail"`
}

type jsonSummary struct {
	Changes   int `json:"changes"`
	Applied   int `json:"applied"`
	Conflicts int `json:"conflicts"`
	Errors    int `json:"errors"`
}

type jsonReport struct {
	Mode    string       `json:"mode"`
	Actions []jsonAction `json:"actions"`
	Summary jsonSummary  `json:"summary"`
	Errors  []string     `json:"errors"`
}

func deployJSON(stdout io.Writer, fail func(string), roots []string, p *plan.Plan, check bool) int {
	report := jsonReport{
		Mode:    "check",
		Actions: make([]jsonAction, 0, len(p.Actions)),
		Errors:  []string{},
	}
	missing := 0
	for _, a := range p.Actions {
		report.Actions = append(report.Actions, jsonAction{Type: a.Type, Target: a.Target, Source: a.Source, Detail: a.Detail})
		switch {
		case a.Changed():
			report.Summary.Changes++
		case a.IsConflict():
			report.Summary.Conflicts++
		case a.Type == plan.Missing:
			missing++
		}
	}
	if !check {
		report.Mode = "apply"
		res := apply.Run(p.Actions, roots)
		// The text summary counts missing-source no-ops as successful; the
		// JSON count is for change actions that completed successfully.
		report.Summary.Applied = res.Applied - missing
		report.Summary.Errors = len(res.Errors)
		for _, err := range res.Errors {
			report.Errors = append(report.Errors, err.Error())
		}
	}
	if err := json.NewEncoder(stdout).Encode(report); err != nil {
		fail("write JSON report: " + err.Error())
		return 2
	}
	if report.Summary.Conflicts > 0 || report.Summary.Errors > 0 {
		return 2
	}
	if check && report.Summary.Changes > 0 {
		return 1
	}
	return 0
}
