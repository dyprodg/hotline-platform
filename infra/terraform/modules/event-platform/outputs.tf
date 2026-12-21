output "event_bus_name" {
  description = "Bus the rules are attached to; the bridge publishes here."
  value       = local.bus_name
}

output "event_bus_arn" {
  value = local.bus_arn
}

output "queue_urls" {
  description = "Queue URL per event family."
  value       = { for k, q in aws_sqs_queue.this : k => q.url }
}

output "dead_letter_queue_urls" {
  value = { for k, q in aws_sqs_queue.dlq : k => q.url }
}

output "lake_bucket" {
  value = aws_s3_bucket.lake.bucket
}
