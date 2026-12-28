.PHONY: test eval

test:
	docker compose -f compose.test.yaml run --rm --build test

eval:
	docker compose -f compose.test.yaml run --rm --build eval
