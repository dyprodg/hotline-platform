output "role_arn" {
  description = "Role for aws-actions/configure-aws-credentials (role-to-assume). Not a secret, but store it as an Actions variable: the repository is public."
  value       = aws_iam_role.deploy.arn
}

output "provider_arn" {
  description = "The GitHub OIDC provider of the account."
  value       = local.provider_arn
}
