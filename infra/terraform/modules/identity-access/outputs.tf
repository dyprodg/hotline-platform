output "scp_ids" {
  description = "Service control policies, attached to scp_target_id."
  value = {
    baseline = aws_organizations_policy.baseline.id
    regions  = aws_organizations_policy.regions.id
  }
}

output "permission_sets" {
  description = "Permission set ARNs. Only readonly is assigned permanently."
  value = {
    readonly = aws_ssoadmin_permission_set.readonly.arn
    operator = aws_ssoadmin_permission_set.operator.arn
  }
}

output "session_durations" {
  description = "Session length per permission set, ISO 8601."
  value = {
    readonly = aws_ssoadmin_permission_set.readonly.session_duration
    operator = aws_ssoadmin_permission_set.operator.session_duration
  }
}

output "managed_policies" {
  description = "AWS managed policies per permission set. The operator set has none."
  value       = local.managed_policies
}

output "executor_role_arn" {
  description = "Role the elevation workflow (Lambda) runs under."
  value       = aws_iam_role.executor.arn
}

output "elevated_role_arn" {
  description = "Role assumed by the executor for an approved request."
  value       = aws_iam_role.elevated.arn
}

output "request_table" {
  description = "DynamoDB table of elevation requests."
  value       = aws_dynamodb_table.requests.name
}

output "audit_bucket" {
  description = "Object Lock bucket holding the audit log."
  value       = aws_s3_bucket.audit.id
}

output "events_topic_arn" {
  description = "SNS topic for request, approval and expiry events."
  value       = aws_sns_topic.events.arn
}

output "kms_key_arn" {
  description = "Key encrypting requests, audit log and events."
  value       = aws_kms_key.access.arn
}
