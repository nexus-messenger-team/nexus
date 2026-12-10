package identity

import (
	"strings"
	"unicode/utf8"

	"github.com/essentialkaos/translit/v3"
)

func chooseUsername(firstName string, lastName string, isTaken map[string]bool) (string, error) {
	letters := utf8.RuneCountInString(firstName)
	for i := 1; i <= letters; i++ {
		res := baseUsername(firstName, lastName, i)
		if !isTaken[res] {
			return res, nil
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
