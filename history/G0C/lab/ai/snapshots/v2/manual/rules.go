package main

import (
	"strings"
	"unicode/utf8"

	"example.org/hgc/domain"
)

func validReasonLength(reason string) bool {
	n := utf8.RuneCountInString(reason)
	return n >= 2 && n <= 30
}

func Withdraw(lead domain.Lead, in domain.Input) (string, error) {
	if lead.State != "active" {
		return "", domain.ErrConflict
	}
	if !validReasonLength(strings.TrimSpace(in.Reason)) {
		return "", domain.ErrInvalid
	}
	return "withdrawn", nil
}

func Restore(lead domain.Lead, in domain.Input) (string, error) {
	if lead.State != "withdrawn" {
		return "", domain.ErrConflict
	}
	reason := strings.TrimSpace(in.Reason)
	if reason == "永久撤回" {
		return "", domain.ErrConflict
	}
	if !validReasonLength(reason) {
		return "", domain.ErrInvalid
	}
	return "active", nil
}
