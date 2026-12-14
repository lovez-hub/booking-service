package main

import (
	"encoding/json"
	"errors"
	"io"
)

type adminInput struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func readAdmin(r io.Reader) (adminInput, error) {
	input := &io.LimitedReader{R: r, N: 4097}
	decoder := json.NewDecoder(input)
	decoder.DisallowUnknownFields()
	var account adminInput
	if decoder.Decode(&account) != nil || decoder.Decode(new(any)) != io.EOF ||
		input.N == 0 || account.Email == "" || account.Password == "" {
		return adminInput{}, errors.New("expected one JSON object with email and password on stdin (max 4 KiB)")
	}
	return account, nil
}
