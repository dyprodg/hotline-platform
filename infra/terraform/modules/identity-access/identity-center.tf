# Human access through IAM Identity Center. Two permission sets:
#
#   <name>-readonly   ReadOnlyAccess, up to 4 h, assigned to one group for good
#   <name>-operator   platform resources only, up to 1 h, never assigned for good
#
# The operator set is assigned to one user for one request by the elevation
# workflow (elevation.tf) and removed again when the grant expires.

locals {
  account   = data.aws_caller_identity.current.account_id
  partition = data.aws_partition.current.partition

  sso_instance_arn = tolist(data.aws_ssoadmin_instances.this.arns)[0]

  # AWS managed policies per permission set. The operator set has none on
  # purpose: AdministratorAccess or PowerUserAccess would reach past the
  # platform. Its rights come from the inline policy below.
  managed_policies = {
    readonly = ["arn:${local.partition}:iam::aws:policy/ReadOnlyAccess"]
    operator = []
  }
}

data "aws_caller_identity" "current" {}
data "aws_partition" "current" {}
data "aws_ssoadmin_instances" "this" {}

resource "aws_ssoadmin_permission_set" "readonly" {
  name             = "${var.name}-readonly"
  description      = "Read-only view of the account."
  instance_arn     = local.sso_instance_arn
  session_duration = var.readonly_session_duration
  tags             = var.tags
}

resource "aws_ssoadmin_permission_set" "operator" {
  name             = "${var.name}-operator"
  description      = "Change platform resources. Granted per request, never permanently."
  instance_arn     = local.sso_instance_arn
  session_duration = var.operator_session_duration
  tags             = var.tags
}

resource "aws_ssoadmin_managed_policy_attachment" "readonly" {
  for_each           = toset(local.managed_policies.readonly)
  instance_arn       = local.sso_instance_arn
  permission_set_arn = aws_ssoadmin_permission_set.readonly.arn
  managed_policy_arn = each.value
}

# Resources carrying the name prefix, in any account the set is granted in.
# Region limits come from the SCP. The access machinery itself (audit log,
# request table, key, topic, roles) is denied, so an operator cannot erase
# the trace of their own grant.
data "aws_iam_policy_document" "operator" {
  statement {
    sid = "PlatformResources"
    actions = [
      "dynamodb:*",
      "events:*",
      "logs:*",
      "s3:*",
      "sns:*",
      "sqs:*",
    ]
    resources = [
      "arn:${local.partition}:dynamodb:*:*:table/${var.name}-*",
      "arn:${local.partition}:events:*:*:event-bus/${var.name}*",
      "arn:${local.partition}:events:*:*:rule/${var.name}*",
      "arn:${local.partition}:logs:*:*:log-group:/hotline/${var.name}*",
      "arn:${local.partition}:s3:::${var.name}-*",
      "arn:${local.partition}:sns:*:*:${var.name}-*",
      "arn:${local.partition}:sqs:*:*:${var.name}-*",
    ]
  }

  statement {
    sid    = "NoIdentityOrAccountChanges"
    effect = "Deny"
    actions = [
      "account:*",
      "iam:*",
      "identitystore:*",
      "organizations:*",
      "sso:*",
    ]
    resources = ["*"]
  }

  statement {
    sid     = "KeepAccessRecords"
    effect  = "Deny"
    actions = ["*"]
    resources = [
      aws_dynamodb_table.requests.arn,
      "${aws_dynamodb_table.requests.arn}/*",
      aws_s3_bucket.audit.arn,
      "${aws_s3_bucket.audit.arn}/*",
      aws_sns_topic.events.arn,
      aws_kms_key.access.arn,
    ]
  }
}

resource "aws_ssoadmin_permission_set_inline_policy" "operator" {
  instance_arn       = local.sso_instance_arn
  permission_set_arn = aws_ssoadmin_permission_set.operator.arn
  inline_policy      = data.aws_iam_policy_document.operator.json
}

# The only permanent assignment.
resource "aws_ssoadmin_account_assignment" "readonly" {
  instance_arn       = local.sso_instance_arn
  permission_set_arn = aws_ssoadmin_permission_set.readonly.arn
  principal_id       = var.readonly_group_id
  principal_type     = "GROUP"
  target_id          = var.account_id
  target_type        = "AWS_ACCOUNT"
}
