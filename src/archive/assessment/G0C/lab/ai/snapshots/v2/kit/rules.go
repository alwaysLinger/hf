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
	if _, err := validateReason(in.Reason); err != nil {
		return "", err
	}
	return "withdrawn", nil
}

func Restore(lead domain.Lead, in domain.Input) (string, error) {
	if lead.State != "withdrawn" {
		return "", domain.ErrConflict
	}
	reason, err := validateReason(in.Reason)
	if err != nil {
		return "", err
	}
	if reason == "永久撤回" {
		return "", domain.ErrConflict
	}
	return "active", nil
}

func validateReason(raw string) (string, error) {
	reason := strings.TrimSpace(raw)
	if n := utf8.RuneCountInString(reason); n < 2 || n > 30 {
		return "", domain.ErrInvalid
	}
	return reason, nil
}
