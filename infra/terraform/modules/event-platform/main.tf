# The AWS side of the event platform: an event bus, one rule per event
# family, a queue with a dead-letter queue behind each rule, and the data
# lake bucket the ingest service writes to.
#
#   event bus ─ rule "conversations" (detail-type v2.detail.events.conversation.*) ─▶ SQS ─▶ DLQ
#             └ rule "agents"        (detail-type v2.users.*)                       ─▶ SQS ─▶ DLQ

locals {
  create_bus = var.event_bus_name == ""

  families = {
    conversations = "v2.detail.events.conversation."
    agents        = "v2.users."
  }
}

resource "aws_cloudwatch_event_bus" "this" {
  count = local.create_bus ? 1 : 0
  name  = var.name
  tags  = var.tags
}

data "aws_cloudwatch_event_bus" "existing" {
  count = local.create_bus ? 0 : 1
  name  = var.event_bus_name
}

# Taken from the resources, so rules wait until the bus exists.
locals {
  bus_name = local.create_bus ? aws_cloudwatch_event_bus.this[0].name : data.aws_cloudwatch_event_bus.existing[0].name
  bus_arn  = local.create_bus ? aws_cloudwatch_event_bus.this[0].arn : data.aws_cloudwatch_event_bus.existing[0].arn
}

resource "aws_sqs_queue" "dlq" {
  for_each                  = local.families
  name                      = "${var.name}-${each.key}-dlq"
  message_retention_seconds = 1209600 # 14 days, the maximum
  sqs_managed_sse_enabled   = true
  tags                      = var.tags
}

resource "aws_sqs_queue" "this" {
  for_each                   = local.families
  name                       = "${var.name}-${each.key}"
  message_retention_seconds  = var.message_retention_seconds
  visibility_timeout_seconds = 60
  receive_wait_time_seconds  = 20 # long polling
  sqs_managed_sse_enabled    = true
  redrive_policy = jsonencode({
    deadLetterTargetArn = aws_sqs_queue.dlq[each.key].arn
    maxReceiveCount     = var.max_receive_count
  })
  tags = var.tags
}

resource "aws_cloudwatch_event_rule" "this" {
  for_each       = local.families
  name           = "${var.name}-${each.key}"
  description    = "Genesys ${each.key} events to SQS"
  event_bus_name = local.bus_name
  event_pattern = jsonencode({
    "detail-type" = [{ prefix = each.value }]
  })
  tags = var.tags
}

resource "aws_cloudwatch_event_target" "this" {
  for_each       = local.families
  rule           = aws_cloudwatch_event_rule.this[each.key].name
  event_bus_name = local.bus_name
  target_id      = "sqs"
  arn            = aws_sqs_queue.this[each.key].arn
  retry_policy {
    maximum_event_age_in_seconds = 86400
    maximum_retry_attempts       = 185
  }
}

# Only this rule may send to its queue.
data "aws_iam_policy_document" "queue" {
  for_each = local.families
  statement {
    sid       = "EventBridgeRule"
    actions   = ["sqs:SendMessage"]
    resources = [aws_sqs_queue.this[each.key].arn]
    principals {
      type        = "Service"
      identifiers = ["events.amazonaws.com"]
    }
    condition {
      test     = "ArnEquals"
      variable = "aws:SourceArn"
      values   = [aws_cloudwatch_event_rule.this[each.key].arn]
    }
  }
}

resource "aws_sqs_queue_policy" "this" {
  for_each  = local.families
  queue_url = aws_sqs_queue.this[each.key].id
  policy    = data.aws_iam_policy_document.queue[each.key].json
}

# Data lake: private, encrypted, versioned, TLS only.
resource "aws_s3_bucket" "lake" {
  bucket = "${var.name}-lake"
  tags   = var.tags
}

resource "aws_s3_bucket_public_access_block" "lake" {
  bucket                  = aws_s3_bucket.lake.id
  block_public_acls       = true
  block_public_policy     = true
  ignore_public_acls      = true
  restrict_public_buckets = true
}

resource "aws_s3_bucket_ownership_controls" "lake" {
  bucket = aws_s3_bucket.lake.id
  rule {
    object_ownership = "BucketOwnerEnforced"
  }
}

resource "aws_s3_bucket_versioning" "lake" {
  bucket = aws_s3_bucket.lake.id
  versioning_configuration {
    status = "Enabled"
  }
}

resource "aws_s3_bucket_server_side_encryption_configuration" "lake" {
  bucket = aws_s3_bucket.lake.id
  rule {
    apply_server_side_encryption_by_default {
      sse_algorithm = "AES256"
    }
  }
}

resource "aws_s3_bucket_lifecycle_configuration" "lake" {
  bucket = aws_s3_bucket.lake.id
  rule {
    id     = "expire-raw"
    status = "Enabled"
    filter {
      prefix = "raw/"
    }
    expiration {
      days = var.raw_retention_days
    }
    noncurrent_version_expiration {
      noncurrent_days = 7
    }
  }
}

data "aws_iam_policy_document" "lake" {
  statement {
    sid     = "DenyInsecureTransport"
    effect  = "Deny"
    actions = ["s3:*"]
    resources = [
      aws_s3_bucket.lake.arn,
      "${aws_s3_bucket.lake.arn}/*",
    ]
    principals {
      type        = "*"
      identifiers = ["*"]
    }
    condition {
      test     = "Bool"
      variable = "aws:SecureTransport"
      values   = ["false"]
    }
  }
}

resource "aws_s3_bucket_policy" "lake" {
  bucket     = aws_s3_bucket.lake.id
  policy     = data.aws_iam_policy_document.lake.json
  depends_on = [aws_s3_bucket_public_access_block.lake]
}
