# The images of the e2e tests other than the keeper (api, proxy, sentinel and cli), built in one job of
# .github/workflows/ci-run-on-pr.yaml, in parallel, each with its own GitHub Actions cache (#486)

group "default" {
  targets = ["api", "proxy", "sentinel", "cli"]
}

target "_e2e" {
  context   = "."
  platforms = ["linux/amd64"]
}

target "api" {
  inherits   = ["_e2e"]
  dockerfile = "Dockerfile.api"
  # the e2e tests use <image>:latest
  tags       = ["api:latest"]
  cache-from = ["type=gha,scope=api"]
  cache-to   = ["type=gha,mode=max,scope=api"]
}

target "proxy" {
  inherits   = ["_e2e"]
  dockerfile = "Dockerfile.proxy"
  tags       = ["proxy:latest"]
  cache-from = ["type=gha,scope=proxy"]
  cache-to   = ["type=gha,mode=max,scope=proxy"]
}

target "sentinel" {
  inherits   = ["_e2e"]
  dockerfile = "Dockerfile.sentinel"
  tags       = ["sentinel:latest"]
  cache-from = ["type=gha,scope=sentinel"]
  cache-to   = ["type=gha,mode=max,scope=sentinel"]
}

target "cli" {
  inherits   = ["_e2e"]
  dockerfile = "Dockerfile.cli"
  tags       = ["cli:latest"]
  cache-from = ["type=gha,scope=cli"]
  cache-to   = ["type=gha,mode=max,scope=cli"]
}
