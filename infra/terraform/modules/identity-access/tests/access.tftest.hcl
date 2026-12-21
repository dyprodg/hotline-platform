# Checks the guardrails, the permission sets and the elevation path. The
# provider is mocked: no AWS account, no credentials, nothing is created.
#
#   terraform -chdir=infra/terraform/modules/identity-access init -backend=false
#   terraform -chdir=infra/terraform/modules/identity-access test

mock_provider "aws" {
  # Computed values (ARNs) get mock values already during plan, so the
  # policies that reference them can be inspected.
  override_during = plan

  mock_data "aws_caller_identity" {
    defaults = { account_id = "000000000000" }
  }
  mock_data "aws_partition" {
    defaults = { partition = "aws" }
  }
  mock_data "aws_region" {
    defaults = { region = "eu-central-2" }
  }
  mock_data "aws_ssoadmin_instances" {
    defaults = {
      arns               = ["arn:aws:sso:::instance/ssoins-0000000000000000"]
      identity_store_ids = ["d-0000000000"]
    }
  }
  mock_data "aws_iam_policy_document" {
    defaults = { json = "{}", minified_json = "{}" }
  }
}

override_resource {
  target          = aws_iam_role.executor
  override_during = plan
  values = {
    arn = "arn:aws:iam::000000000000:role/hotline-dev-elevation-executor"
  }
}

override_resource {
  target          = aws_iam_policy.operator
  override_during = plan
  values = {
    arn = "arn:aws:iam::000000000000:policy/hotline-dev-operator"
  }
}

override_resource {
  target          = aws_ssoadmin_permission_set.readonly
  override_during = plan
  values = {
    arn = "arn:aws:sso:::permissionSet/ssoins-0000000000000000/ps-readonly0000000"
  }
}

override_resource {
  target          = aws_ssoadmin_permission_set.operator
  override_during = plan
  values = {
    arn = "arn:aws:sso:::permissionSet/ssoins-0000000000000000/ps-operator0000000"
  }
}

override_resource {
  target          = aws_kms_key.access
  override_during = plan
  values = {
    arn    = "arn:aws:kms:eu-central-2:000000000000:key/00000000-0000-0000-0000-000000000000"
    key_id = "00000000-0000-0000-0000-000000000000"
  }
}

variables {
  name              = "hotline-dev"
  account_id        = "000000000000"
  scp_target_id     = "ou-abcd-00000000"
  readonly_group_id = "00000000-0000-0000-0000-000000000000"
}

run "scp_denies_root_user" {
  command = plan

  assert {
    condition = one([
      for s in data.aws_iam_policy_document.scp_baseline.statement : s
      if s.sid == "DenyRootUser"
      ]).effect == "Deny" && contains(one([
        for s in data.aws_iam_policy_document.scp_baseline.statement : s if s.sid == "DenyRootUser"
    ]).actions, "*")
    error_message = "The baseline SCP must deny every action to the root user."
  }
  assert {
    condition = one([
      for c in one([for s in data.aws_iam_policy_document.scp_baseline.statement : s if s.sid == "DenyRootUser"]).condition :
      c.values if c.variable == "aws:PrincipalArn" && c.test == "StringLike"
    ]) == tolist(["arn:aws:iam::*:root"])
    error_message = "The root user is matched by principal ARN."
  }
}

run "scp_protects_audit_trail" {
  command = plan

  assert {
    condition = alltrue([
      for a in ["cloudtrail:StopLogging", "cloudtrail:DeleteTrail", "cloudtrail:UpdateTrail", "cloudtrail:PutEventSelectors"] :
      contains(one([for s in data.aws_iam_policy_document.scp_baseline.statement : s if s.sid == "ProtectCloudTrail"]).actions, a)
    ])
    error_message = "CloudTrail must not be stopped, deleted or changed."
  }
  assert {
    condition = alltrue([
      for a in ["config:StopConfigurationRecorder", "config:DeleteConfigurationRecorder", "config:DeleteDeliveryChannel"] :
      contains(one([for s in data.aws_iam_policy_document.scp_baseline.statement : s if s.sid == "ProtectConfig"]).actions, a)
    ])
    error_message = "The Config recorder must not be stopped or deleted."
  }
  assert {
    condition     = alltrue([for s in data.aws_iam_policy_document.scp_baseline.statement : s.effect == "Deny"])
    error_message = "The baseline SCP only denies."
  }
}

run "scp_denies_leaving_the_organization" {
  command = plan

  assert {
    condition = one([
      for s in data.aws_iam_policy_document.scp_baseline.statement : s.actions if s.sid == "DenyLeaveOrganization"
    ]) == toset(["organizations:LeaveOrganization"])
    error_message = "Accounts must not leave the organization."
  }
  assert {
    condition     = aws_organizations_policy.baseline.type == "SERVICE_CONTROL_POLICY" && aws_organizations_policy_attachment.baseline.target_id == "ou-abcd-00000000"
    error_message = "The baseline SCP is attached to the target."
  }
}

run "scp_restricts_regions" {
  command = plan

  assert {
    condition = one([
      for c in one([for s in data.aws_iam_policy_document.scp_regions.statement : s if s.sid == "DenyOutsideAllowedRegions"]).condition :
      c.values if c.variable == "aws:RequestedRegion" && c.test == "StringNotEquals"
    ]) == tolist(["eu-central-2", "eu-central-1"])
    error_message = "Regional services only in Zurich and Frankfurt."
  }
  assert {
    condition = alltrue([
      for a in ["iam:*", "organizations:*", "sts:*", "support:*", "sso:*", "identitystore:*", "cloudfront:*", "route53:*", "budgets:*"] :
      contains(one(data.aws_iam_policy_document.scp_regions.statement).not_actions, a)
    ])
    error_message = "Global services are exempt from the region guardrail."
  }
  assert {
    condition     = try(length(one(data.aws_iam_policy_document.scp_regions.statement).actions), 0) == 0
    error_message = "The region guardrail uses NotAction, never Action."
  }
  assert {
    condition     = aws_organizations_policy.regions.type == "SERVICE_CONTROL_POLICY" && aws_organizations_policy_attachment.regions.target_id == "ou-abcd-00000000"
    error_message = "The region SCP is attached to the target."
  }
}

run "permission_set_durations" {
  command = plan

  assert {
    condition     = aws_ssoadmin_permission_set.readonly.session_duration == "PT4H"
    error_message = "Read-only sessions last four hours."
  }
  assert {
    condition     = aws_ssoadmin_permission_set.operator.session_duration == "PT1H"
    error_message = "Elevated sessions last one hour."
  }
  assert {
    condition = alltrue([
      for d in values(output.session_durations) :
      try(tonumber(regex("^PT(\\d+)H$", d)[0]) * 60, tonumber(regex("^PT(\\d+)M$", d)[0])) <= 240
    ])
    error_message = "No permission set may last longer than four hours."
  }
}

run "rejects_a_readonly_session_over_four_hours" {
  command = plan
  variables {
    readonly_session_duration = "PT8H"
  }
  expect_failures = [var.readonly_session_duration]
}

run "rejects_an_operator_session_over_one_hour" {
  command = plan
  variables {
    operator_session_duration = "PT2H"
  }
  expect_failures = [var.operator_session_duration]
}

run "elevated_access_is_not_administrator" {
  command = plan

  assert {
    condition     = length(output.managed_policies.operator) == 0
    error_message = "The operator permission set gets no AWS managed policy."
  }
  assert {
    condition = alltrue([
      for p in flatten(values(output.managed_policies)) : !strcontains(p, "AdministratorAccess") && !strcontains(p, "PowerUserAccess")
    ])
    error_message = "No permission set gets AdministratorAccess or PowerUserAccess."
  }
  assert {
    condition = (
      aws_iam_role_policy_attachment.elevated.policy_arn == "arn:aws:iam::000000000000:policy/hotline-dev-operator" &&
      aws_iam_role.elevated.permissions_boundary == "arn:aws:iam::000000000000:policy/hotline-dev-operator"
    )
    error_message = "The elevated role has the scoped operator policy, also as its boundary."
  }
  assert {
    condition = alltrue(flatten([
      for s in data.aws_iam_policy_document.operator.statement : [for a in s.actions : a != "*"] if s.effect != "Deny"
    ]))
    error_message = "The operator policy allows no '*' action."
  }
  assert {
    condition = alltrue(flatten([
      for s in data.aws_iam_policy_document.operator.statement : [for r in s.resources : strcontains(r, "hotline-dev")] if s.effect != "Deny"
    ]))
    error_message = "Every allowed resource carries the name prefix."
  }
  assert {
    condition = alltrue([
      for a in ["iam:*", "sso:*", "organizations:*"] :
      contains(one([for s in data.aws_iam_policy_document.operator.statement : s.actions if s.sid == "NoIdentityOrAccountChanges"]), a)
    ])
    error_message = "The operator must not change identities or the organization."
  }
}

run "only_readonly_is_assigned_permanently" {
  command = plan

  assert {
    condition = (
      aws_ssoadmin_account_assignment.readonly.permission_set_arn == aws_ssoadmin_permission_set.readonly.arn &&
      aws_ssoadmin_account_assignment.readonly.principal_type == "GROUP" &&
      aws_ssoadmin_account_assignment.readonly.principal_id == "00000000-0000-0000-0000-000000000000"
    )
    error_message = "The read-only group is the one permanent assignment."
  }
  assert {
    condition = one([
      for s in data.aws_iam_policy_document.executor.statement : s.resources if s.sid == "GrantOperatorSet"
    ]) == toset(["arn:aws:sso:::instance/ssoins-0000000000000000", aws_ssoadmin_permission_set.operator.arn, "arn:aws:sso:::account/000000000000"])
    error_message = "The executor grants the operator set only, in one account only."
  }
}

run "audit_log_is_immutable" {
  command = plan

  assert {
    condition     = aws_s3_bucket.audit.object_lock_enabled
    error_message = "The audit bucket has Object Lock."
  }
  assert {
    condition = (
      one(aws_s3_bucket_object_lock_configuration.audit.rule).default_retention[0].mode == "COMPLIANCE" &&
      one(aws_s3_bucket_object_lock_configuration.audit.rule).default_retention[0].days == 400
    )
    error_message = "Audit records are locked in compliance mode."
  }
  assert {
    condition     = one(aws_s3_bucket_versioning.audit.versioning_configuration).status == "Enabled"
    error_message = "The audit bucket is versioned."
  }
  assert {
    condition = (
      one(one(aws_s3_bucket_server_side_encryption_configuration.audit.rule).apply_server_side_encryption_by_default).sse_algorithm == "aws:kms" &&
      one(one(aws_s3_bucket_server_side_encryption_configuration.audit.rule).apply_server_side_encryption_by_default).kms_master_key_id == aws_kms_key.access.arn
    )
    error_message = "The audit log is encrypted with the customer managed key."
  }
  assert {
    condition = alltrue([
      aws_s3_bucket_public_access_block.audit.block_public_acls,
      aws_s3_bucket_public_access_block.audit.block_public_policy,
      aws_s3_bucket_public_access_block.audit.ignore_public_acls,
      aws_s3_bucket_public_access_block.audit.restrict_public_buckets,
    ])
    error_message = "The audit bucket is never public."
  }
  assert {
    condition = alltrue([
      for sid in ["DenyInsecureTransport", "DenyDelete"] :
      contains([for s in data.aws_iam_policy_document.audit.statement : s.sid if s.effect == "Deny"], sid)
    ])
    error_message = "The bucket policy denies plain HTTP and deletion."
  }
  assert {
    condition     = aws_kms_key.access.enable_key_rotation
    error_message = "The key rotates."
  }
  assert {
    condition     = aws_sns_topic.events.kms_master_key_id == aws_kms_key.access.arn
    error_message = "The event topic is encrypted."
  }
}

run "request_table_encrypted_and_recoverable" {
  command = plan

  assert {
    condition     = one(aws_dynamodb_table.requests.server_side_encryption).enabled && one(aws_dynamodb_table.requests.server_side_encryption).kms_key_arn == aws_kms_key.access.arn
    error_message = "Requests are encrypted with the customer managed key."
  }
  assert {
    condition     = one(aws_dynamodb_table.requests.point_in_time_recovery).enabled
    error_message = "The request table has point-in-time recovery."
  }
  assert {
    condition     = one(aws_dynamodb_table.requests.ttl).enabled && one(aws_dynamodb_table.requests.ttl).attribute_name == "expires_at"
    error_message = "Old requests expire through TTL."
  }
}

run "no_wildcard_principals" {
  command = plan

  assert {
    condition = alltrue(flatten([
      for d in [
        data.aws_iam_policy_document.executor_trust,
        data.aws_iam_policy_document.elevated_trust,
        data.aws_iam_policy_document.audit,
        data.aws_iam_policy_document.key,
        ] : [
        for s in d.statement : [
          for p in s.principals : length(p.identifiers) > 0 && !contains(p.identifiers, "*")
        ]
      ]
    ]))
    error_message = "No policy may name '*' as principal."
  }
  assert {
    condition = alltrue(flatten([
      for d in [data.aws_iam_policy_document.executor_trust, data.aws_iam_policy_document.elevated_trust] : [
        for s in d.statement : length(s.principals) > 0 && length(s.not_principals) == 0
      ]
    ]))
    error_message = "Every trust statement names its principal."
  }
}

run "elevated_role_is_short_and_bound_to_the_executor" {
  command = plan

  assert {
    condition     = aws_iam_role.elevated.max_session_duration <= 3600
    error_message = "Elevated sessions last one hour at most."
  }
  assert {
    condition = one(flatten([
      for s in data.aws_iam_policy_document.elevated_trust.statement : [for p in s.principals : p.identifiers]
    ])) == "arn:aws:iam::000000000000:role/hotline-dev-elevation-executor"
    error_message = "Only the executor role may assume the elevated role."
  }
  assert {
    condition = alltrue([
      for v in ["sts:SourceIdentity", "aws:RequestTag/elevation-request", "aws:PrincipalTag/hotline-access"] :
      contains(flatten([for s in data.aws_iam_policy_document.elevated_trust.statement : [for c in s.condition : c.variable]]), v)
    ])
    error_message = "The elevated role requires the requester as SourceIdentity, the request id and the executor tag."
  }
}

run "rejects_a_region_typo" {
  command = plan
  variables {
    allowed_regions = ["eu-central"]
  }
  expect_failures = [var.allowed_regions]
}
