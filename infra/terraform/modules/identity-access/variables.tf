variable "name" {
  description = "Name prefix of the platform, e.g. hotline-dev. Permission set names add up to nine characters; AWS allows 32."
  type        = string
  validation {
    condition     = can(regex("^[a-z][a-z0-9-]{2,19}$", var.name))
    error_message = "Use 3 to 20 lowercase letters, digits or dashes, starting with a letter."
  }
}

variable "account_id" {
  description = "AWS account the platform runs in. Read-only access is assigned there; elevated access is granted there for one request at a time."
  type        = string
  validation {
    condition     = can(regex("^[0-9]{12}$", var.account_id))
    error_message = "Use a 12-digit account id."
  }
}

variable "scp_target_id" {
  description = "Organization root (r-...) or organizational unit (ou-...) the guardrails attach to."
  type        = string
  validation {
    condition     = can(regex("^(r-[0-9a-z]{4,32}|ou-[0-9a-z]{4,32}-[a-z0-9]{8,32})$", var.scp_target_id))
    error_message = "Use a root id (r-...) or an organizational unit id (ou-...)."
  }
}

variable "allowed_regions" {
  description = "Regions where regional services may be used. Zurich first, Frankfurt as the fallback."
  type        = list(string)
  default     = ["eu-central-2", "eu-central-1"]
  validation {
    condition     = length(var.allowed_regions) > 0 && alltrue([for r in var.allowed_regions : can(regex("^[a-z]{2}(-[a-z]+)+-[0-9]$", r))])
    error_message = "List at least one region code, e.g. eu-central-2."
  }
}

variable "readonly_group_id" {
  description = "Identity Store group that gets the read-only permission set permanently."
  type        = string
  validation {
    condition     = can(regex("^[A-Za-z0-9-]{1,47}$", var.readonly_group_id))
    error_message = "Use an Identity Store group id."
  }
}

variable "readonly_session_duration" {
  description = "Session length of the read-only permission set, ISO 8601. At most four hours."
  type        = string
  default     = "PT4H"
  validation {
    condition     = can(regex("^PT[1-4]H$", var.readonly_session_duration))
    error_message = "Use PT1H to PT4H. No session may last longer than four hours."
  }
}

variable "operator_session_duration" {
  description = "Session length of the elevated permission set, ISO 8601. At most one hour, the same cap as the elevation request."
  type        = string
  default     = "PT1H"
  validation {
    condition     = contains(["PT15M", "PT30M", "PT45M", "PT1H"], var.operator_session_duration)
    error_message = "Use PT15M, PT30M, PT45M or PT1H. Elevated sessions last one hour at most."
  }
}

variable "audit_retention_days" {
  description = "Days every audit record stays undeletable (Object Lock, compliance mode). Nobody, not even the account root, can shorten it."
  type        = number
  default     = 400
  validation {
    condition     = var.audit_retention_days >= 1 && var.audit_retention_days <= 3650
    error_message = "Use 1 to 3650 days."
  }
}

variable "tags" {
  description = "Tags for every resource."
  type        = map(string)
  default     = {}
}
