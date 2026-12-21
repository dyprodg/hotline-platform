# 0007 Access: guardrails, short sessions, elevation on request

- Status: proposed (validated only, nothing applied)
- Date: 2026-12-21

## Context

The platform has no AWS account of its own yet. CI already reaches AWS
without a stored key (ADR 0004, `modules/github-oidc`). People need access
too: reading every day, changing things rarely. Standing admin rights are the
largest risk in an account, and a record of who did what is worthless if the
same person can delete it.

Nothing here is applied. The module waits for the owner's decision on the AWS
account (standalone account or an organization with Identity Center). Until
then it is checked by `terraform validate` and `terraform test` against a
mocked provider, and the workflow rules by a Go simulator.

## Decision

1. **Guardrails as SCPs** (`infra/terraform/modules/identity-access/organization.tf`),
   attached to the organization root or an OU:
   - deny every action to the root user (`aws:PrincipalArn` `arn:aws:iam::*:root`);
   - deny `cloudtrail:StopLogging`, `DeleteTrail`, `UpdateTrail`,
     `PutEventSelectors` and stopping or deleting the Config recorder;
   - deny `organizations:LeaveOrganization`;
   - deny regional services outside `eu-central-2` and `eu-central-1`.
     `NotAction` exempts global services (IAM, STS, Organizations, Identity
     Center, CloudFront, Route 53, billing, support).

   SCPs do not apply to the management account; it runs nothing else.
2. **Two Identity Center permission sets**, no IAM users:

   | Set | Rights | Session | Assigned |
   | --- | --- | --- | --- |
   | `<name>-readonly` | AWS managed `ReadOnlyAccess` | PT4H | one group, permanently |
   | `<name>-operator` | inline policy: resources with the name prefix; denies IAM, Organizations, Identity Center and the access records | PT1H | never permanently, only per request |

   Variable validation rejects any session longer than PT4H, and any operator
   session longer than PT1H. No set gets `AdministratorAccess`.
3. **Elevation on request** (`elevation.tf`):

   ```
   request ─▶ DynamoDB <name>-access-requests ─▶ SNS <name>-access-events ─▶ approvers
   approve ─▶ executor (Lambda role) ─┬─ assign <name>-operator to the requester
                                      └─ or assume <name>-elevated, SourceIdentity = requester
   deadline ─▶ executor removes the assignment; role sessions end by themselves
   every step ─▶ S3 <name>-access-audit-<account>, Object Lock COMPLIANCE
   ```

   - Rules in the executor: the requester cannot approve; only listed
     approvers can; at most one hour; a request nobody approves within 30
     minutes lapses; a grant can be revoked early; a second approval is
     refused.
   - The table has point-in-time recovery, SSE with a customer managed key
     (rotation on) and a TTL attribute. TTL only tidies up: AWS deletes
     expired items up to days late, so expiry is enforced by the executor
     and by the session limits.
   - The audit bucket is versioned, KMS-encrypted, never public, locked in
     compliance mode for `audit_retention_days` (default 400), and its policy
     denies plain HTTP, deletion and other keys. Nobody, not even root, can
     delete a record before then. CloudTrail records the same calls, and
     `SourceIdentity` shows the requester on every event.
   - The `<name>-elevated` role trusts only the executor role, requires
     `sts:SourceIdentity`, the `elevation-request` session tag and the
     executor's principal tag, and allows 3600 seconds. No policy in the
     module names `*` as principal. MFA is checked at Identity Center sign-in;
     a Lambda session cannot carry it.
   - The Lambda code is not written yet. The module holds the role it runs
     under, with rights to write requests and audit records, never to delete
     them, and to grant exactly one permission set in exactly one account.
4. **Simulator** (`internal/access`): the same flow in memory with an
   injectable clock. Every transition (requested, approved, approval_denied,
   lapsed, expired, revoked) is appended to a log where each entry carries the
   SHA-256 of the previous one; `Verify` finds edited, inserted, removed or
   reordered entries. The Lambda will write the same entries to the audit
   bucket, so the chain can be checked there too.

## Tests

| Rule | Where |
| --- | --- |
| root denied, CloudTrail and Config protected, no leaving, regions | `tests/access.tftest.hcl`: `scp_*` |
| PT4H and PT1H, nothing above PT4H, invalid values rejected | `permission_set_durations`, `rejects_a_readonly_session_over_four_hours`, `rejects_an_operator_session_over_one_hour` |
| no AdministratorAccess, only read-only assigned permanently | `elevated_access_is_not_administrator`, `only_readonly_is_assigned_permanently` |
| audit log immutable, table encrypted and recoverable | `audit_log_is_immutable`, `request_table_encrypted_and_recoverable` |
| no `*` principal, elevated role ≤ 3600 s and bound to the executor | `no_wildcard_principals`, `elevated_role_is_short_and_bound_to_the_executor` |
| self-approval, non-approver, duplicate approval, duration cap, pending timeout, early revoke, expiry, tamper detection | `internal/access/access_test.go` |

```sh
terraform -chdir=infra/terraform/modules/identity-access init -backend=false
terraform -chdir=infra/terraform/modules/identity-access test
go test -race ./internal/access/
```

## Consequences

- Nobody holds write access by default. Changing the platform by hand takes a
  request, a second person and at most an hour.
- A lost approver list or a broken executor blocks elevation. The break-glass
  path is the management account, which the SCPs do not cover; its use shows
  in CloudTrail.
- Audit records cannot be deleted for `audit_retention_days`, including by
  mistake. Shortening the retention only affects new records.
- The region guardrail blocks any new global service not on the exemption
  list until it is added.
- Applying needs: the account decision, an Identity Center instance, the
  read-only group id, the SCP target id, and the Lambda code.
