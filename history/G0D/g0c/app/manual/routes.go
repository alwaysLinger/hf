package main

import "example.org/hgc/domain"

func routes() domain.Spec {
	return domain.Spec{
		CRUD: []string{"create", "get", "update", "delete"},
		Actions: []domain.Action{
			{Name: "withdraw", Rule: Withdraw},
			{Name: "restore", Rule: Restore},
		},
	}
}
