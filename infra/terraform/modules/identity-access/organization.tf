# Guardrails for every account below the target: service control policies
# limit what any principal can do, whatever its IAM policies allow. They do
# not apply to the management account itself.
#
#   root/OU ─┬─ <name>-baseline   no root user, audit trail stays on, no leaving
#            └─ <name>-regions    regional services only in allowed_regions
#
# Not applied: the module waits for the owner's AWS account decision
# (docs/adr/0007-access.md).

locals {
  # Global services, or services that only answer in us-east-1. The region
  # guardrail must not block them, or IAM, billing and support stop working.
  global_actions = [
    "account:*",
    "acm:*",
    "aws-marketplace:*",
    "aws-portal:*",
    "billing:*",
    "budgets:*",
    "ce:*",
    "cloudfront:*",
    "cur:*",
    "globalaccelerator:*",
    "health:*",
    "iam:*",
    "identitystore:*",
    "kms:*",
    "networkmanager:*",
    "organizations:*",
    "pricing:*",
    "route53:*",
    "route53domains:*",
    "s3:GetAccountPublic*",
    "s3:ListAllMyBuckets",
    "s3:PutAccountPublic*",
    "shield:*",
    "sso:*",
    "sso-directory:*",
    "sts:*",
    "support:*",
    "tax:*",
    "trustedadvisor:*",
    "waf:*",
    "wafv2:*",
  ]
}

# SCPs carry no principal: they filter every principal in the account.
data "aws_iam_policy_document" "scp_baseline" {
  # The root user has no MFA policy, no session limit and no SourceIdentity.
  # Everyday and emergency work goes through Identity Center.
  statement {
    sid       = "DenyRootUser"
    effect    = "Deny"
    actions   = ["*"]
    resources = ["*"]
    condition {
      test     = "StringLike"
      variable = "aws:PrincipalArn"
      values   = ["arn:${local.partition}:iam::*:root"]
    }
  }

  # Whoever is inside must not be able to switch off the record of it.
  statement {
    sid    = "ProtectCloudTrail"
    effect = "Deny"
    actions = [
      "cloudtrail:DeleteTrail",
      "cloudtrail:PutEventSelectors",
      "cloudtrail:StopLogging",
      "cloudtrail:UpdateTrail",
    ]
    resources = ["*"]
  }

  statement {
    sid    = "ProtectConfig"
    effect = "Deny"
    actions = [
      "config:DeleteConfigurationRecorder",
      "config:DeleteDeliveryChannel",
      "config:DeleteRetentionConfiguration",
      "config:StopConfigurationRecorder",
    ]
    resources = ["*"]
  }

  # An account outside the organization has no guardrails at all.
  statement {
    sid       = "DenyLeaveOrganization"
    effect    = "Deny"
    actions   = ["organizations:LeaveOrganization"]
    resources = ["*"]
  }
}

# Data stays in Switzerland, Frankfurt is the fallback. NotAction exempts the
# global services above; everything else is denied outside allowed_regions.
data "aws_iam_policy_document" "scp_regions" {
  statement {
    sid         = "DenyOutsideAllowedRegions"
    effect      = "Deny"
    not_actions = local.global_actions
    resources   = ["*"]
    condition {
      test     = "StringNotEquals"
      variable = "aws:RequestedRegion"
      values   = var.allowed_regions
    }
  }
}

resource "aws_organizations_policy" "baseline" {
  name        = "${var.name}-baseline"
  description = "No root user, CloudTrail and Config stay on, no leaving the organization."
  type        = "SERVICE_CONTROL_POLICY"
  content     = data.aws_iam_policy_document.scp_baseline.minified_json
  tags        = var.tags
}

resource "aws_organizations_policy" "regions" {
  name        = "${var.name}-regions"
  description = "Regional services only in ${join(", ", var.allowed_regions)}."
  type        = "SERVICE_CONTROL_POLICY"
  content     = data.aws_iam_policy_document.scp_regions.minified_json
  tags        = var.tags
}

resource "aws_organizations_policy_attachment" "baseline" {
  policy_id = aws_organizations_policy.baseline.id
  target_id = var.scp_target_id
}

resource "aws_organizations_policy_attachment" "regions" {
  policy_id = aws_organizations_policy.regions.id
  target_id = var.scp_target_id
}
