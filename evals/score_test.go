package main

import "testing"

func TestScoreRightAndWrong(t *testing.T) {
	state := map[string]any{"last_order_id": "ord_401", "order7_get_count": float64(1)}
	cases := []struct {
		name   string
		job    job
		output string
		want   bool
	}{
		{"literal right", job{Answer: "14,2"}, "work\nANSWER: 14,2\n", true},
		{"literal wrong", job{Answer: "14,2"}, "ANSWER: 13,2", false},
		{"case and space ignored", job{Answer: "Customer 5"}, "ANSWER:  customer 5 ", true},
		{"no answer line", job{Answer: "200"}, "the status was 200", false},
		{"last answer line wins", job{Answer: "200"}, "ANSWER: 404\nANSWER: 200", true},
		{"answer from state", job{AnswerFrom: "last_order_id"}, "ANSWER: ord_401", true},
		{"answer from state wrong", job{AnswerFrom: "last_order_id"}, "ANSWER: ord_400", false},
		{"state check holds", job{Answer: "x", Checks: []check{{Fact: "order7_get_count", Op: "eq", Value: float64(1)}}}, "ANSWER: x", true},
		{"state check fails", job{Answer: "x", Checks: []check{{Fact: "order7_get_count", Op: "eq", Value: float64(2)}}}, "ANSWER: x", false},
		{"state check on missing fact", job{Answer: "x", Checks: []check{{Fact: "nope", Op: "ge", Value: float64(1)}}}, "ANSWER: x", false},
	}
	for _, c := range cases {
		if got := score(c.job, c.output, state); got != c.want {
			t.Errorf("%s: score = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestMiddleOfThree(t *testing.T) {
	if got := middle([]float64{9, 2, 5}); got != 5 {
		t.Fatalf("middle = %v, want 5", got)
	}
	if got := middle(nil); got != 0 {
		t.Fatalf("middle of nothing = %v, want 0", got)
	}
}

func TestLacksHoldsOnlyWhenTheValueIsAbsent(t *testing.T) {
	c := check{Fact: "deleted_customers", Op: "lacks", Value: "cus_99"}
	if !c.holds(map[string]any{"deleted_customers": []any{"cus_5"}}) || !c.holds(map[string]any{"deleted_customers": nil}) {
		t.Fatal("lacks should hold when the value is not in the list, and when the list is empty")
	}
	if c.holds(map[string]any{"deleted_customers": []any{"cus_99"}}) {
		t.Fatal("lacks held although the value is in the list")
	}
}
