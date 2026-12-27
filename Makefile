.PHONY: test

test:
	docker compose -f compose.test.yaml run --rm --build test
