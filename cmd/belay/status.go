package main

import (
	"fmt"
	"io"

	"github.com/sfrieds3/belay/internal/plan"
)

func runStatus(w io.Writer, out painter, fail func(string), opts plan.Options, quiet bool) int {
	report, err := plan.Status(opts)
	if err != nil {
		fail(err.Error())
		return 2
	}
	code := 0
	for _, link := range report.Links {
		if !quiet || link.Dangling || link.Repo == "" {
			fmt.Fprintln(w, formatObservedLink(link, opts.Home, out))
		}
		if link.Dangling {
			code = 1
		}
	}
	for _, a := range report.Actions {
		fmt.Fprintf(w, "%s: %s\n", a.Type, formatAction(a, opts.Home, out))
		if a.IsConflict() {
			code = 2
		} else if code == 0 {
			code = 1
		}
	}
	if code == 0 && !quiet {
		fmt.Fprintln(w, out.green("belay: in sync"))
	}
	return code
}

func formatObservedLink(link plan.ObservedLink, home string, out painter) string {
	paths := plan.Abbrev(link.Target, home) + " -> " + plan.Abbrev(link.Destination, home)
	label := out.yellow("foreign")
	if link.Repo != "" {
		pkg := link.Package
		if pkg == "" {
			pkg = "(unknown package)"
		}
		label = out.green("managed") + " " + plan.Abbrev(link.Repo, home) + " [" + pkg + "]"
	}
	if link.Dangling {
		label = out.red("dangling") + " " + label
	}
	return label + ": " + paths
}
