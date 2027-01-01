registry_uri = public.ecr.aws/t5m8k1a3
image_name = grocer-discord-bot
repository = ${image_name}
repository_uri = ${registry_uri}/${repository}
tag = ${shell git describe --tags}

ifndef tag
tag = ${shell git rev-parse --short HEAD^}
endif

# Same default as the bot. An exported GROCER_BOT_DSN overrides it.
GROCER_BOT_DSN ?= db/gorm.db

.PHONY: full_e2e
full_e2e:
	sh e2e/e2e.sh

.PHONY: full_e2e_api
full_e2e_api:
	sh e2e/e2e_api.sh

.PHONY: e2e
e2e:
	go test -tags=integration ./e2e/... -v -count=1

.PHONY: e2e_api_seed
e2e_api_seed:
	sqlite3 $(GROCER_BOT_DSN) < e2e/api/seed.sql

.PHONY: e2e_api
e2e_api:
	go test -tags=api ./e2e/api/... -v -count=1

.PHONY: healthcheck
healthcheck:
	go test -tags=healthcheck ./e2e/healthcheck/... -v -count=1

docker_login:
	aws ecr-public get-login-password --region us-east-1 | docker login --username AWS --password-stdin $(registry_uri)

docker_build:
	docker build -t ${image_name}:latest -t ${image_name}:${tag} --build-arg version=$(tag) .

publish: docker_build docker_login
	docker tag ${image_name}:latest ${repository_uri}:latest
	docker tag ${image_name}:${tag} ${repository_uri}:${tag}
	docker push ${repository_uri}:latest
	docker push ${repository_uri}:${tag}

air:
	air -c .air.toml