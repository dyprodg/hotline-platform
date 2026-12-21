variable "name" {
  description = "Name prefix of the platform the role manages, e.g. hotline-dev. The role may only touch resources with this prefix."
  type        = string
  validation {
    condition     = can(regex("^[a-z][a-z0-9-]{2,30}$", var.name))
    error_message = "Use 3 to 31 lowercase letters, digits or dashes, starting with a letter."
  }
}

variable "repository" {
  description = "GitHub repository that may assume the role, as owner/name."
  type        = string
  default     = "dyprodg/hotline-platform"
  validation {
    condition     = can(regex("^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$", var.repository))
    error_message = "Use owner/name without wildcards."
  }
}

variable "environment" {
  description = <<-EOT
    GitHub Actions environment a job must run in. The environment's own rules
    (allowed branches, reviewers) then decide who can reach AWS. Pull requests
    from forks never match.
  EOT
  type        = string
  default     = "production"
  validation {
    condition     = can(regex("^[A-Za-z0-9_-]+$", var.environment))
    error_message = "Use letters, digits, dashes or underscores; no wildcards."
  }
}

variable "create_provider" {
  description = "Create the OIDC provider. An AWS account holds only one per URL; set to false if it already exists."
  type        = bool
  default     = true
}

variable "max_session_duration" {
  description = "Longest session in seconds."
  type        = number
  default     = 3600
  validation {
    condition     = var.max_session_duration >= 3600 && var.max_session_duration <= 43200
    error_message = "AWS allows 3600 to 43200 seconds."
  }
}

variable "tags" {
  description = "Tags for every resource."
  type        = map(string)
  default     = {}
}
