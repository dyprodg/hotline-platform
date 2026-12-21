# The event platform against a local AWS emulator (MiniStack). Nothing here
# reaches real AWS: credentials are dummies and every endpoint is local.
#
#   docker compose --profile aws up -d ministack
#   terraform -chdir=infra/terraform/envs/local init
#   terraform -chdir=infra/terraform/envs/local apply

terraform {
  required_version = ">= 1.9"
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.0"
    }
  }
}

variable "endpoint" {
  description = "URL of the emulator."
  type        = string
  default     = "http://localhost:4566"
}

provider "aws" {
  region                      = "eu-central-2"
  access_key                  = "test"
  secret_key                  = "test"
  skip_credentials_validation = true
  skip_metadata_api_check     = true
  skip_requesting_account_id  = true
  skip_region_validation      = true
  s3_use_path_style           = true

  endpoints {
    events = var.endpoint
    iam    = var.endpoint
    s3     = var.endpoint
    sqs    = var.endpoint
    sts    = var.endpoint
  }

  default_tags {
    tags = {
      project     = "hotline-platform"
      environment = "local"
      managed-by  = "terraform"
    }
  }
}

module "event_platform" {
  source = "../../modules/event-platform"
  name   = "hotline-local"
}

output "event_bus_name" {
  value = module.event_platform.event_bus_name
}

output "queue_urls" {
  value = module.event_platform.queue_urls
}

output "lake_bucket" {
  value = module.event_platform.lake_bucket
}
