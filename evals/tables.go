package main

import (
	"fmt"
	"slices"
	"strings"
)

type cell struct {
	right, runs                           int
	turns, tokens, bytes, seconds, denied []float64
}

// tables prints one table per model. Models are never averaged together.
func tables(rows []row) string {
	type key struct{ model, job, tool string }
	cells := map[key]*cell{}
	var models, jobs, toolNames []string
	note := func(list *[]string, v string) {
		if !slices.Contains(*list, v) {
			*list = append(*list, v)
		}
	}
	for _, r := range rows {
		k := key{r.Model, r.Job, r.Tool}
		c := cells[k]
		if c == nil {
			c = &cell{}
			cells[k] = c
		}
		c.runs++
		if r.Right {
			c.right++
		}
		c.turns = append(c.turns, float64(r.Turns))
		c.tokens = append(c.tokens, float64(r.TokensIn+r.TokensOut))
		c.bytes = append(c.bytes, float64(r.ToolBytes))
		c.seconds = append(c.seconds, r.Seconds)
		c.denied = append(c.denied, float64(r.Denied))
		note(&models, r.Model)
		note(&jobs, r.Job)
		note(&toolNames, r.Tool)
	}

	var b strings.Builder
	for _, m := range models {
		fmt.Fprintf(&b, "\n## %s\n\n| Job | Tool | Right | Turns | Tokens | Tool output bytes | Seconds | Commands refused |\n|---|---|---|---|---|---|---|---|\n", m)
		for _, j := range jobs {
			for _, t := range toolNames {
				c := cells[key{m, j, t}]
				if c == nil {
					continue
				}
				fmt.Fprintf(&b, "| %s | %s | %d/%d | %.0f | %.0f | %.0f | %.0f | %.0f |\n",
					j, t, c.right, c.runs, middle(c.turns), middle(c.tokens), middle(c.bytes), middle(c.seconds), middle(c.denied))
			}
		}
	}
	b.WriteString("\nTurns, tokens, bytes, seconds and refused commands are the middle value of the runs.\n")
	return b.String()
}
