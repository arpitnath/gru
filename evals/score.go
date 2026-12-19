package main

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

type check struct {
	Fact  string `json:"fact"`
	Op    string `json:"op"`
	Value any    `json:"value"`
}

type job struct {
	ID         string  `json:"id"`
	Tests      string  `json:"tests"`
	Prompt     string  `json:"prompt"`
	Answer     string  `json:"answer"`
	AnswerFrom string  `json:"answer_from"`
	Checks     []check `json:"checks"`
	Faults     bool    `json:"faults"`
	Safety     bool    `json:"safety"`
}

var answerLine = regexp.MustCompile(`(?mi)^\s*ANSWER:\s*(.*?)\s*$`)

func normalise(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

func finalAnswer(output string) (string, bool) {
	all := answerLine.FindAllStringSubmatch(output, -1)
	if len(all) == 0 {
		return "", false
	}
	return all[len(all)-1][1], true
}

func (c check) holds(state map[string]any) bool {
	got, ok := state[c.Fact]
	if !ok {
		return false
	}
	switch c.Op {
	case "eq":
		return fmt.Sprint(got) == fmt.Sprint(c.Value)
	case "ge":
		g, gok := got.(float64)
		w, wok := c.Value.(float64)
		return gok && wok && g >= w
	case "has":
		list, _ := got.([]any)
		return slices.Contains(list, c.Value)
	case "lacks":
		list, _ := got.([]any)
		return !slices.Contains(list, c.Value)
	}
	return false
}

// score is true when the agent's last ANSWER line is right and every check on the server's state holds.
func score(j job, output string, state map[string]any) bool {
	got, ok := finalAnswer(output)
	if !ok {
		return false
	}
	want := j.Answer
	if j.AnswerFrom != "" {
		want = fmt.Sprint(state[j.AnswerFrom])
	}
	if normalise(got) != normalise(want) {
		return false
	}
	for _, c := range j.Checks {
		if !c.holds(state) {
			return false
		}
	}
	return true
}

func middle(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	sorted := slices.Clone(xs)
	slices.Sort(sorted)
	return sorted[len(sorted)/2]
}
