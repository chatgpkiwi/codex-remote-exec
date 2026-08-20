package domain

import "testing"

func TestReasoningEffortValidate(t *testing.T) {
	for _, tc := range []struct {
		v  ReasoningEffort
		ok bool
	}{{ReasoningLow, true}, {ReasoningMedium, true}, {ReasoningHigh, true}, {"", false}, {"MAX", false}} {
		if err := tc.v.Validate(); (err == nil) != tc.ok {
			t.Errorf("%q validation = %v", tc.v, err)
		}
	}
}
