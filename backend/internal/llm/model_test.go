package llm

import "testing"

func TestCheckModel(t *testing.T) {
	tests := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"", "claude-sonnet-5-5", false}, // default (D-01)
		{"claude-sonnet-5-5", "claude-sonnet-5-5", false},
		{"claude-opus-5-5", "claude-opus-5-5", false},
		{" claude-opus-5-5 ", "claude-opus-5-5", false},
		{"claude-haiku-5-5", "", true},
		{"claude-opus-5", "", true},
		{"claude-opus-5-5-20260401", "", true},
		{"gpt-5", "", true},
	}
	for _, tc := range tests {
		t.Run(tc.in, func(t *testing.T) {
			got, err := CheckModel(tc.in)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
