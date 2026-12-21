variable "name" {
  description = "Prefix for every resource, e.g. hotline-dev."
  type        = string
  validation {
    condition     = can(regex("^[a-z][a-z0-9-]{2,30}$", var.name))
    error_message = "Use 3 to 31 lowercase letters, digits or dashes, starting with a letter."
  }
}

variable "event_bus_name" {
  description = <<-EOT
    Event bus to attach the rules to. Leave empty to create a custom bus
    named after var.name. For a real Genesys integration, pass the name of
    the partner event bus that AWS creates from the partner event source.
  EOT
  type        = string
  default     = ""
}

variable "message_retention_seconds" {
  description = "How long the queues keep undelivered messages."
  type        = number
  default     = 345600 # 4 days
}

variable "max_receive_count" {
  description = "Deliveries before a message moves to the dead-letter queue."
  type        = number
  default     = 5
}

variable "raw_retention_days" {
  description = "Days the data lake keeps raw events before they expire."
  type        = number
  default     = 90
}

variable "tags" {
  description = "Tags for every resource."
  type        = map(string)
  default     = {}
}
