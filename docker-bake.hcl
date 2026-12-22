# Builds one image per service from the shared Dockerfile.
#
#   docker buildx bake --load              # all services, local images
#   docker buildx bake --load kpi-service  # one service

variable "REGISTRY" { default = "ghcr.io/dyprodg/hotline-platform" }
variable "VERSION"  { default = "dev" }

group "default" {
  targets = ["hotline-sim", "simulator", "event-gateway", "kpi-service", "wallboard-api", "crm-service", "eventbridge-bridge"]
}

target "_common" {
  context    = "."
  dockerfile = "Dockerfile"
  args       = { VERSION = VERSION }
}

target "hotline-sim" {
  inherits = ["_common"]
  args     = { SERVICE = "hotline-sim" }
  tags     = ["${REGISTRY}/hotline-sim:${VERSION}"]
}

target "simulator" {
  inherits = ["_common"]
  args     = { SERVICE = "simulator" }
  tags     = ["${REGISTRY}/simulator:${VERSION}"]
}

target "event-gateway" {
  inherits = ["_common"]
  args     = { SERVICE = "event-gateway" }
  tags     = ["${REGISTRY}/event-gateway:${VERSION}"]
}

target "kpi-service" {
  inherits = ["_common"]
  args     = { SERVICE = "kpi-service" }
  tags     = ["${REGISTRY}/kpi-service:${VERSION}"]
}

target "wallboard-api" {
  inherits = ["_common"]
  target   = "wallboard-api" # with the front end
  args     = { SERVICE = "wallboard-api" }
  tags     = ["${REGISTRY}/wallboard-api:${VERSION}"]
}

target "crm-service" {
  inherits = ["_common"]
  target   = "crm-service" # with a data directory owned by nonroot
  args     = { SERVICE = "crm-service" }
  tags     = ["${REGISTRY}/crm-service:${VERSION}"]
}

target "eventbridge-bridge" {
  inherits = ["_common"]
  args     = { SERVICE = "eventbridge-bridge" }
  tags     = ["${REGISTRY}/eventbridge-bridge:${VERSION}"]
}
