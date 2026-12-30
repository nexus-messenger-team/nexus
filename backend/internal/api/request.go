package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"unicode/utf8"
)

// decodeStringField принимает один объект с единственным строковым полем.
// Обычный Decode в структуру допускает повторные ключи и другой регистр.
func decodeStringField(w http.ResponseWriter, r *http.Request, name string, maxBytes int64) (string, bool) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBytes))
	if err != nil || !utf8.Valid(data) {
		return "", false
	}

	dec := json.NewDecoder(bytes.NewReader(data))
	if token, err := dec.Token(); err != nil || token != json.Delim('{') {
		return "", false
	}
	if key, err := dec.Token(); err != nil || key != name {
		return "", false
	}
	var value *string
	if err := dec.Decode(&value); err != nil || value == nil {
		return "", false
	}
	if token, err := dec.Token(); err != nil || token != json.Delim('}') {
		return "", false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return "", false
	}
	return *value, true
}

func parseID(value string) (uint64, bool) {
	if value == "" || value[0] == '0' {
		return 0, false
	}
	id, err := strconv.ParseUint(value, 10, 63)
	return id, err == nil
}
