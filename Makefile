SHELL := /bin/bash

.PHONY: check workspace test verify generate live release-check acceptance preview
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
release-check:
	bash scripts/check.sh release
acceptance:
	bash scripts/m7-acceptance.sh
preview:
	bash scripts/m7-dist.sh
