package identity

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/essentialkaos/translit/v3"
)

func chooseUsername(firstName string, lastName string, isTaken map[string]bool) (string, error) {
	letters := utf8.RuneCountInString(firstName)
	if letters == 0 {
		return "", ErrUsernameCandidatesExhausted
	}

	var fullName string
	for i := 1; i <= letters; i++ {
		candidate := baseUsername(firstName, lastName, i)
		if candidate == fullName {
			continue
		}
		if !isTaken[candidate] {
			return candidate, nil
		}
		fullName = candidate
	}

	for suffix := 1; ; suffix++ {
		candidate := fullName + strconv.Itoa(suffix)
		if !isTaken[candidate] {
			return candidate, nil
		}
	}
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
