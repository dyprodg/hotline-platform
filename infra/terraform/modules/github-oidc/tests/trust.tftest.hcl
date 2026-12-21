# Checks who may assume the role and what it may touch. The provider is
# mocked: no AWS account, no credentials, nothing is created.
#
#   terraform -chdir=infra/terraform/modules/github-oidc init -backend=false
#   terraform -chdir=infra/terraform/modules/github-oidc test

mock_provider "aws" {
  mock_data "aws_caller_identity" {
    defaults = { account_id = "000000000000" }
  }
  mock_data "aws_partition" {
    defaults = { partition = "aws" }
  }
  mock_data "aws_region" {
    defaults = { region = "eu-central-2" }
  }
  mock_data "aws_iam_policy_document" {
    defaults = { json = "{}" }
  }
}

variables {
  name            = "hotline-dev"
  create_provider = false
}

run "only_this_repository_and_environment" {
  command = plan

  assert {
    condition = one([
      for c in data.aws_iam_policy_document.trust.statement[0].condition : c.values
      if c.variable == "token.actions.githubusercontent.com:sub" && c.test == "StringEquals"
    ]) == tolist(["repo:dyprodg/hotline-platform:environment:production"])
    error_message = "The subject must match one repository and one environment exactly."
  }
  assert {
    condition = one([
      for c in data.aws_iam_policy_document.trust.statement[0].condition : c.values
      if c.variable == "token.actions.githubusercontent.com:aud" && c.test == "StringEquals"
    ]) == tolist(["sts.amazonaws.com"])
    error_message = "The audience must be AWS STS."
  }
}

run "no_iam_and_no_foreign_resources" {
  command = plan

  assert {
    condition = alltrue(flatten([
      for s in data.aws_iam_policy_document.deploy.statement : [
        for a in s.actions : !startswith(a, "iam:") && !startswith(a, "sts:") && a != "*"
      ]
    ]))
    error_message = "The role must not be able to change IAM."
  }
  assert {
    condition = alltrue(flatten([
      for s in data.aws_iam_policy_document.deploy.statement : [for r in s.resources : strcontains(r, "hotline-dev")]
    ]))
    error_message = "Every resource must carry the name prefix."
  }
}

run "rejects_a_wildcard_repository" {
  command = plan
  variables {
    repository = "dyprodg/*"
  }
  expect_failures = [var.repository]
}
