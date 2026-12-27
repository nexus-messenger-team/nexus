package identity

import (
	"errors"
	"fmt"
	"slices"
	"testing"
)

func TestBaseUsername(t *testing.T) {
	tests := []struct {
		firstName string
		count     int
		want      string
	}{
		{
			firstName: "Марина",
			count:     1,
			want:      "m.orlova",
		},
		{
			firstName: "Марина",
			count:     2,
			want:      "ma.orlova",
		},
		{
			firstName: "Жанна",
			count:     1,
			want:      "zh.orlova",
		},
	}

	for _, tc := range tests {
		got := baseUsername(tc.firstName, "Орлова", tc.count)
		if got != tc.want {
			t.Errorf("baseUsername(%q, Орлова, %d) = %q, want %q", tc.firstName, tc.count, got, tc.want)
		}
	}
}

func TestChooseUsername(t *testing.T) {
	tests := []struct {
		users     map[string]bool
		firstName string
		lastName  string
		want      string
		errWant   error
	}{
		{
			users:     map[string]bool{"m.orlova": false},
			firstName: "Марина",
			lastName:  "Орлова",
			want:      "m.orlova",
			errWant:   nil,
		},
		{
			users:     map[string]bool{"m.orlova": true},
			firstName: "Марина",
			lastName:  "Орлова",
			want:      "ma.orlova",
			errWant:   nil,
		},
		{
			users:     map[string]bool{"l.smith": true},
			firstName: "Li",
			lastName:  "Smith",
			want:      "li.smith",
			errWant:   nil,
		},
		{
			users: map[string]bool{
				"l.smith":  true,
				"li.smith": true,
			},
			firstName: "Li",
			lastName:  "Smith",
			want:      "li.smith1",
		},
		{
			users: map[string]bool{
				"i.atmazhitov":  true,
				"il.atmazhitov": true,
			},
			firstName: "Илья",
			lastName:  "Атмажитов",
			want:      "ilia.atmazhitov",
		},
		{
			users: map[string]bool{
				"i.atmazhitov":     true,
				"il.atmazhitov":    true,
				"ilia.atmazhitov":  true,
				"ilia.atmazhitov1": true,
				"ilia.atmazhitov3": true,
			},
			firstName: "Илья",
			lastName:  "Атмажитов",
			want:      "ilia.atmazhitov2",
		},
		{
			firstName: "",
			lastName:  "Smith",
			errWant:   ErrUsernameCandidatesExhausted,
		},
	}

	for _, tc := range tests {
		got, err := chooseUsername(tc.firstName, tc.lastName, tc.users)

		if got != tc.want {
			t.Errorf("chooseUsername(%q, %q): got %q, want %q",
				tc.firstName, tc.lastName, got, tc.want)
		}
		if !errors.Is(err, tc.errWant) {
			t.Errorf("chooseUsername(%q, %q): got error %v, want %v",
				tc.firstName, tc.lastName, err, tc.errWant)
		}
	}
}

func TestUsernameCandidates(t *testing.T) {
	t.Run("ordered unique candidates", func(t *testing.T) {
		got := slices.Collect(usernameCandidates("Илья", "Атмажитов"))
		want := []string{
			"i.atmazhitov",
			"il.atmazhitov",
			"ilia.atmazhitov",
		}
		for suffix := 1; suffix <= maxUsernameSuffix; suffix++ {
			want = append(want, fmt.Sprintf("ilia.atmazhitov%d", suffix))
		}
		if !slices.Equal(got, want) {
			t.Errorf("candidates = %v, want %v", got, want)
		}
	})

	t.Run("stop after first candidate", func(t *testing.T) {
		for candidate := range usernameCandidates("Li", "Smith") {
			if candidate != "l.smith" {
				t.Errorf("first candidate = %q, want l.smith", candidate)
			}
			break
		}
	})

	t.Run("empty name", func(t *testing.T) {
		if got := slices.Collect(usernameCandidates("", "Smith")); len(got) != 0 {
			t.Errorf("empty name produced candidates: %v", got)
		}
	})

	t.Run("exhaustion", func(t *testing.T) {
		taken := map[string]bool{
			"l.smith":  true,
			"li.smith": true,
		}
		for suffix := 1; suffix <= maxUsernameSuffix; suffix++ {
			taken[fmt.Sprintf("li.smith%d", suffix)] = true
		}
		got, err := chooseUsername("Li", "Smith", taken)
		if got != "" || !errors.Is(err, ErrUsernameCandidatesExhausted) {
			t.Errorf("chooseUsername = %q, %v; want exhaustion", got, err)
		}
	})
}
