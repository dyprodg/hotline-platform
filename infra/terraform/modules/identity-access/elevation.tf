# Time-limited elevation: request ─▶ approval ─▶ grant ─▶ expiry, each step
# written to an audit log nobody can delete.
#
#   requester ── request ──▶ table <name>-access-requests (status, deadline, TTL)
#                                │ topic <name>-access-events ──▶ approvers
#   approver  ── approve ──▶ executor (Lambda, role <name>-elevation-executor)
#                                ├─ assigns permission set <name>-operator to the requester
#                                ├─ or assumes role <name>-elevated with SourceIdentity = requester
#                                └─ appends the step to bucket <name>-access-audit-<account>
#   deadline  ─────────────▶ executor removes the assignment; the role session ends by itself
#
# The rules (no self-approval, listed approvers only, at most one hour, a
# pending request lapses after 30 minutes) live in the executor and are
# simulated and tested in internal/access. The Lambda code is not part of
# this module; only the role it runs under. DynamoDB TTL only tidies the
# table: AWS deletes expired items up to days late, so expiry is enforced by
# the executor and by the session limits, never by TTL.

locals {
  max_elevated_session_seconds = 3600
  executor_tag                 = "elevation-executor"
  audit_bucket                 = "${var.name}-access-audit-${local.account}"
  account_root                 = "arn:${local.partition}:iam::${local.account}:root"
}

# --- Key -------------------------------------------------------------------

# One customer managed key for the table, the audit log and the topic. The
# account root statement lets IAM policies grant use of the key; without it
# the key could become unmanageable.
data "aws_iam_policy_document" "key" {
  statement {
    sid       = "AccountAdministersKey"
    actions   = ["kms:*"]
    resources = ["*"]
    principals {
      type        = "AWS"
      identifiers = [local.account_root]
    }
  }
}

resource "aws_kms_key" "access" {
  description             = "${var.name} access requests and audit log"
  enable_key_rotation     = true
  deletion_window_in_days = 30
  policy                  = data.aws_iam_policy_document.key.json
  tags                    = var.tags
}

resource "aws_kms_alias" "access" {
  name          = "alias/${var.name}-access"
  target_key_id = aws_kms_key.access.key_id
}

# --- Requests ----------------------------------------------------------------

# One item per request. expires_at (epoch seconds) is the later of the grant
# deadline and the pending timeout.
resource "aws_dynamodb_table" "requests" {
  name                        = "${var.name}-access-requests"
  billing_mode                = "PAY_PER_REQUEST"
  hash_key                    = "request_id"
  deletion_protection_enabled = true

  attribute {
    name = "request_id"
    type = "S"
  }

  ttl {
    attribute_name = "expires_at"
    enabled        = true
  }

  point_in_time_recovery {
    enabled = true
  }

  server_side_encryption {
    enabled     = true
    kms_key_arn = aws_kms_key.access.arn
  }

  tags = var.tags
}

# --- Events ------------------------------------------------------------------

# requested, approved, rejected, expired, revoked. Approvers subscribe here.
resource "aws_sns_topic" "events" {
  name              = "${var.name}-access-events"
  kms_master_key_id = aws_kms_key.access.arn
  tags              = var.tags
}

# --- Audit log -----------------------------------------------------------------

# Append-only: every record is locked in compliance mode for
# audit_retention_days. Not even the account root can delete or shorten it.
resource "aws_s3_bucket" "audit" {
  bucket              = local.audit_bucket
  object_lock_enabled = true
  tags                = var.tags
}

resource "aws_s3_bucket_versioning" "audit" {
  bucket = aws_s3_bucket.audit.id
  versioning_configuration {
    status = "Enabled"
  }
}

resource "aws_s3_bucket_object_lock_configuration" "audit" {
  bucket = aws_s3_bucket.audit.id
  rule {
    default_retention {
      mode = "COMPLIANCE"
      days = var.audit_retention_days
    }
  }
  depends_on = [aws_s3_bucket_versioning.audit]
}

resource "aws_s3_bucket_server_side_encryption_configuration" "audit" {
  bucket = aws_s3_bucket.audit.id
  rule {
    apply_server_side_encryption_by_default {
      sse_algorithm     = "aws:kms"
      kms_master_key_id = aws_kms_key.access.arn
    }
    bucket_key_enabled = true
  }
}

resource "aws_s3_bucket_public_access_block" "audit" {
  bucket                  = aws_s3_bucket.audit.id
  block_public_acls       = true
  block_public_policy     = true
  ignore_public_acls      = true
  restrict_public_buckets = true
}

resource "aws_s3_bucket_ownership_controls" "audit" {
  bucket = aws_s3_bucket.audit.id
  rule {
    object_ownership = "BucketOwnerEnforced"
  }
}

# The denies name the account, not "*": every principal of the account is
# covered, and other accounts have no allow to begin with.
data "aws_iam_policy_document" "audit" {
  statement {
    sid     = "DenyInsecureTransport"
    effect  = "Deny"
    actions = ["s3:*"]
    resources = [
      aws_s3_bucket.audit.arn,
      "${aws_s3_bucket.audit.arn}/*",
    ]
    principals {
      type        = "AWS"
      identifiers = [local.account_root]
    }
    condition {
      test     = "Bool"
      variable = "aws:SecureTransport"
      values   = ["false"]
    }
  }

  statement {
    sid    = "DenyDelete"
    effect = "Deny"
    actions = [
      "s3:DeleteBucket",
      "s3:DeleteObject",
      "s3:DeleteObjectVersion",
      "s3:PutLifecycleConfiguration",
    ]
    resources = [
      aws_s3_bucket.audit.arn,
      "${aws_s3_bucket.audit.arn}/*",
    ]
    principals {
      type        = "AWS"
      identifiers = [local.account_root]
    }
  }

  statement {
    sid       = "DenyOtherEncryption"
    effect    = "Deny"
    actions   = ["s3:PutObject"]
    resources = ["${aws_s3_bucket.audit.arn}/*"]
    principals {
      type        = "AWS"
      identifiers = [local.account_root]
    }
    condition {
      test     = "StringNotEqualsIfExists"
      variable = "s3:x-amz-server-side-encryption-aws-kms-key-id"
      values   = [aws_kms_key.access.arn]
    }
  }
}

resource "aws_s3_bucket_policy" "audit" {
  bucket     = aws_s3_bucket.audit.id
  policy     = data.aws_iam_policy_document.audit.json
  depends_on = [aws_s3_bucket_public_access_block.audit]
}

# --- Executor --------------------------------------------------------------------

# The approval workflow runs as this role. Only Lambda in this account can
# assume it.
data "aws_iam_policy_document" "executor_trust" {
  statement {
    actions = ["sts:AssumeRole"]
    principals {
      type        = "Service"
      identifiers = ["lambda.amazonaws.com"]
    }
    condition {
      test     = "StringEquals"
      variable = "aws:SourceAccount"
      values   = [local.account]
    }
  }
}

resource "aws_iam_role" "executor" {
  name                 = "${var.name}-elevation-executor"
  description          = "Runs the elevation workflow: records requests, grants and revokes elevated access."
  assume_role_policy   = data.aws_iam_policy_document.executor_trust.json
  max_session_duration = 3600
  tags                 = merge(var.tags, { "hotline-access" = local.executor_tag })
}

# Writes requests and audit records, never deletes them. Grants exactly one
# permission set in exactly one account.
data "aws_iam_policy_document" "executor" {
  statement {
    sid = "Requests"
    actions = [
      "dynamodb:ConditionCheckItem",
      "dynamodb:GetItem",
      "dynamodb:PutItem",
      "dynamodb:Query",
      "dynamodb:UpdateItem",
    ]
    resources = [aws_dynamodb_table.requests.arn]
  }
  statement {
    sid       = "AuditAppend"
    actions   = ["s3:PutObject"]
    resources = ["${aws_s3_bucket.audit.arn}/*"]
  }
  statement {
    sid       = "Notify"
    actions   = ["sns:Publish"]
    resources = [aws_sns_topic.events.arn]
  }
  statement {
    sid       = "UseKey"
    actions   = ["kms:Decrypt", "kms:Encrypt", "kms:GenerateDataKey"]
    resources = [aws_kms_key.access.arn]
  }
  # Account assignment also needs IAM rights in the target account to create
  # the AWSReservedSSO role; Identity Center does that with its own
  # service-linked role there.
  statement {
    sid = "GrantOperatorSet"
    actions = [
      "sso:CreateAccountAssignment",
      "sso:DeleteAccountAssignment",
      "sso:DescribeAccountAssignmentCreationStatus",
      "sso:DescribeAccountAssignmentDeletionStatus",
      "sso:ListAccountAssignments",
    ]
    resources = [
      local.sso_instance_arn,
      aws_ssoadmin_permission_set.operator.arn,
      "arn:${local.partition}:sso:::account/${var.account_id}",
    ]
  }
  statement {
    sid       = "AssumeElevated"
    actions   = ["sts:AssumeRole", "sts:SetSourceIdentity", "sts:TagSession"]
    resources = [aws_iam_role.elevated.arn]
  }
  statement {
    sid       = "Logs"
    actions   = ["logs:CreateLogGroup", "logs:CreateLogStream", "logs:PutLogEvents"]
    resources = ["arn:${local.partition}:logs:*:${local.account}:log-group:/aws/lambda/${var.name}-elevation*"]
  }
}

resource "aws_iam_role_policy" "executor" {
  name   = "elevation-workflow"
  role   = aws_iam_role.executor.id
  policy = data.aws_iam_policy_document.executor.json
}

# --- Elevated role -----------------------------------------------------------------

# For CLI work and automation. Only the executor can assume it, and only
# after approval, with the requester as SourceIdentity (it sticks to the
# session through role chaining and shows on every CloudTrail event) and the
# request id as a session tag. MFA does not fit here: a Lambda session never
# carries it; the requester proved MFA when signing in to Identity Center.
data "aws_iam_policy_document" "elevated_trust" {
  statement {
    actions = ["sts:AssumeRole", "sts:SetSourceIdentity", "sts:TagSession"]
    principals {
      type        = "AWS"
      identifiers = [aws_iam_role.executor.arn]
    }
    condition {
      test     = "StringEquals"
      variable = "aws:PrincipalTag/hotline-access"
      values   = [local.executor_tag]
    }
    condition {
      test     = "Null"
      variable = "sts:SourceIdentity"
      values   = ["false"]
    }
    condition {
      test     = "Null"
      variable = "aws:RequestTag/elevation-request"
      values   = ["false"]
    }
  }
}

resource "aws_iam_policy" "operator" {
  name        = "${var.name}-operator"
  description = "Platform resources only; no IAM, no access records. Same rules as the operator permission set."
  policy      = data.aws_iam_policy_document.operator.json
  tags        = var.tags
}

# The operator policy is both the permissions and the boundary, so attaching
# anything broader later has no effect.
resource "aws_iam_role" "elevated" {
  name                 = "${var.name}-elevated"
  description          = "Time-limited elevated access, granted per approved request."
  assume_role_policy   = data.aws_iam_policy_document.elevated_trust.json
  max_session_duration = local.max_elevated_session_seconds
  permissions_boundary = aws_iam_policy.operator.arn
  tags                 = var.tags
}

resource "aws_iam_role_policy_attachment" "elevated" {
  role       = aws_iam_role.elevated.name
  policy_arn = aws_iam_policy.operator.arn
}
