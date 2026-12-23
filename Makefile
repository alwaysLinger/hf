SHELL := /bin/bash

.PHONY: check workspace test verify generate live
check:
	bash scripts/check.sh
workspace:
	bash scripts/check.sh workspace
test:
	bash scripts/check.sh core
	bash scripts/check.sh adapters
verify:
	bash scripts/check.sh records
generate:
	go run ./src/cmd/hf generate .
live:
	bash scripts/live.sh
