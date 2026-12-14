package main

import (
	"strings"
	"testing"
)

func TestReadAdmin(t *testing.T) {
	const valid = `{"email":"new@example.test","password":"one time"}`
	for _, invalid := range []string{
		"", "{", "{}", valid + valid, valid + strings.Repeat(" ", 4096),
		`{"password":"one time","email":"new@example.test","role":"user"}`,
	} {
		if _, err := readAdmin(strings.NewReader(invalid)); err == nil || strings.Contains(err.Error(), "one time") {
			t.Fatal("expected a safe error for invalid administrator input")
		}
	}
	input, err := readAdmin(strings.NewReader(valid + "\n"))
	if err != nil || input.Email != "new@example.test" || input.Password != "one time" {
		t.Fatal("expected one complete set of administrator credentials")
	}
}
