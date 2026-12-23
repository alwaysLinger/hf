package main

import (
	"strings"
	"unicode/utf8"

	"example.org/hgc/domain"
)

func Withdraw(lead domain.Lead, in domain.Input) (string, error) {
	if lead.State != "active" {
		return "", domain.ErrConflict
	}
	if n := utf8.RuneCountInString(strings.TrimSpace(in.Reason)); n < 2 || n > 30 {
		return "", domain.ErrInvalid
	}
	return "withdrawn", nil
}
