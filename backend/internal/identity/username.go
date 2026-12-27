package identity

import (
	"iter"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/essentialkaos/translit/v3"
)

const maxUsernameSuffix = 100

func usernameCandidates(firstName string, lastName string) iter.Seq[string] {
	return func(yield func(string) bool) {
		letters := utf8.RuneCountInString(firstName)
		if letters == 0 {
			return
		}

		var fullName string

		for count := 1; count <= letters; count++ {
			candidate := baseUsername(firstName, lastName, count)

			if candidate == fullName {
				continue
			}

			fullName = candidate

			if !yield(candidate) {
				return
			}
		}

		for suffix := 1; suffix <= maxUsernameSuffix; suffix++ {
			candidate := fullName + strconv.Itoa(suffix)

			if !yield(candidate) {
				return
			}
		}
	}
}

func chooseUsername(firstName string, lastName string, isTaken map[string]bool) (string, error) {
	for candidate := range usernameCandidates(firstName, lastName) {
		if !isTaken[candidate] {
			return candidate, nil
		}
	}

	return "", ErrUsernameCandidatesExhausted
}

func baseUsername(firstName string, lastName string, count int) string {
	transliterator := translit.ICAO
	tLast := transliterator(strings.ToLower(lastName))

	var letters string
	var letterTaken int
	for _, v := range firstName {
		if letterTaken >= count {
			break
		}

		letters += transliterator(strings.ToLower(string(v)))
		letterTaken++
	}

	return letters + "." + tLast
}
