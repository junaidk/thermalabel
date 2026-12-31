APP := labelgui
TAG := $(shell git rev-parse --short HEAD)

.PHONY: test release

test:
	go vet ./...
	go test ./...

release:
	@git diff --quiet HEAD || { echo 'error: commit your changes first, because the tag is the commit hash'; exit 1; }
	docker --context nuc-apps build -t own/$(APP):$(TAG) .
	ssh deploy@192.168.88.20 stack-up $(APP) --tag $(TAG)
