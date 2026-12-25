SHELL := /bin/bash

.PHONY: check workspace test verify generate live release-check acceptance preview components components-php orm web web-php jobs jobs-php jobs-live jobs-brokers services services-php services-live services-nacos services-consul observe observe-live config-centers extensions extensions-live extensions-php starter starter-live starter-image contracts contracts-live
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
components:
	bash scripts/m8-check.sh core
components-php:
	bash scripts/m8-check.sh php
orm:
	bash scripts/m9-check.sh core
	bash scripts/m10-check.sh core
web:
	bash scripts/m11-check.sh core
	bash scripts/m11-check.sh demo
web-php:
	bash scripts/m11-check.sh php
jobs:
	bash scripts/m12-check.sh core
	bash scripts/m12-demo.sh
jobs-php:
	bash scripts/m12-check.sh php
jobs-live:
	bash scripts/m12-check.sh live
jobs-brokers:
	bash scripts/m12-brokers.sh
services:
	bash scripts/m13-check.sh core
	bash scripts/m13-demo.sh
services-php:
	bash scripts/m13-check.sh php
	bash scripts/m13-check.sh interop
services-live:
	bash scripts/m13-check.sh grpc
services-nacos:
	bash scripts/m13-check.sh nacos
services-consul:
	bash scripts/m13-check.sh consul

observe:
	bash scripts/m14-check.sh core
	bash scripts/m14-demo.sh
observe-live:
	bash scripts/m14-check.sh live
config-centers:
	bash scripts/m14-centers.sh

extensions:
	bash scripts/m15-core.sh
	bash scripts/m15-demo.sh
extensions-live:
	bash scripts/m15-shop.sh
extensions-php:
	bash scripts/m15-php.sh
starter:
	bash scripts/m16-core.sh
	bash scripts/m16-demo.sh
starter-live:
	bash scripts/m16-live.sh
starter-image:
	bash scripts/m16-image.sh
contracts:
	bash scripts/m17-core.sh
	bash scripts/m17-demo.sh
contracts-live:
	bash scripts/m17-live.sh

.PHONY: stability stability-live soak
stability:
	bash scripts/m18-core.sh
	M18_RACE=1 bash scripts/m18-soak.sh
stability-live:
	bash scripts/m18-queue.sh
	bash scripts/m18-deploy.sh
soak:
	M18_SECONDS=10 M18_ROUNDS=10 bash scripts/m18-soak.sh

.PHONY: parity parity-audit parity-php
parity:
	bash scripts/m19-core.sh
	bash scripts/m19-demo.sh
parity-audit:
	python3 scripts/m19-records.py --check
	bash scripts/m19-audit.sh
parity-php:
	python3 scripts/m19-records.py --check --upstream "$${HYPERF_PHP_HOME:?}/hyperf"
	bash scripts/m19-php.sh

.PHONY: foundation foundation-php
foundation:
	bash scripts/m20-core.sh
	bash scripts/m20-demo.sh
foundation-php:
	bash scripts/m20-php.sh

.PHONY: http-boundaries http-boundaries-php
http-boundaries:
	bash scripts/m21-http.sh
http-boundaries-php:
	bash scripts/m21-http.sh php

.PHONY: data-boundaries data-boundaries-live data-boundaries-php data-boundaries-replica
data-boundaries:
	bash scripts/m22-data.sh core
data-boundaries-live:
	bash scripts/m22-data.sh live
data-boundaries-php:
	bash scripts/m22-data.sh php
data-boundaries-replica:
	bash scripts/m22-data.sh replica

.PHONY: redis-boundaries redis-boundaries-live
redis-boundaries:
	bash scripts/m23-redis.sh core
redis-boundaries-live:
	bash scripts/m23-redis.sh live

.PHONY: candidate-check candidate
candidate-check:
	python3 scripts/m24-candidate.py check
candidate:
	python3 scripts/m24-candidate.py all

.PHONY: beta-check beta-stage
beta-check:
	python3 scripts/m25-release.py check

beta-stage:
	python3 scripts/m25-release.py stage --out "$${OUT:?set OUT to a new directory outside the checkout}"

.PHONY: orm-check orm-live
orm-check:
	bash scripts/m27-data.sh core

orm-live:
	bash scripts/m27-data.sh live

.PHONY: governance-check governance-live
governance-check:
	bash scripts/m28-governance.sh core

governance-live:
	bash scripts/m28-governance.sh live

.PHONY: queue-check queue-live
queue-check:
	bash scripts/m29-queue.sh core

queue-live:
	bash scripts/m29-queue.sh live

.PHONY: broker-check broker-live
broker-check:
	bash scripts/m30-brokers.sh core

broker-live:
	bash scripts/m30-brokers.sh live

.PHONY: telemetry-check telemetry-live
telemetry-check:
	bash scripts/m31-observe.sh core

telemetry-live:
	bash scripts/m31-observe.sh live

.PHONY: sentry-check sentry-live
sentry-check:
	bash scripts/m32-sentry.sh core

sentry-live:
	bash scripts/m32-sentry.sh live

.PHONY: wiring-check wiring-live
wiring-check:
	bash scripts/m33-components.sh core

wiring-live:
	bash scripts/m33-components.sh live

.PHONY: component-check component-live
component-check:
	bash scripts/m34-components.sh core

component-live:
	bash scripts/m34-components.sh live
