# Scenarios and planted patterns

A scenario is a YAML file. `extends: other.yaml` loads another file first
and overrides it: maps merge, lists and values replace. Unknown keys are
errors, so a typo never silently changes a run.

## The company

*Musterwerk Energie AG* is fictional. It runs a hotline from Monday to
Friday, 07:00 to 19:00, and on Saturday morning, with four teams at two
sites:

| Team | Site | Agents | Skills |
| --- | --- | --- | --- |
| Bern A | Bern | 15 | billing, moving, general, outage |
| Bern B | Bern | 11 | billing, outage, general |
| Olten C | Olten | 13 | sales, moving, general |
| Olten Fachberatung | Olten | 7 | expert, sales |

Six intents (billing, moving, outage, contract, solar, general) feed six
queues. Billing and moving overflow to the general queue after 90 seconds,
expert advice to sales after two minutes.

## Planted patterns

These are deliberate. They give the dashboards something real to find, and
`internal/kpi` tests fail if they disappear.

| Pattern | How it is planted | How it shows |
| --- | --- | --- |
| Late Monday start | Bern A's early shift starts 07:30 on Mondays | Service level Monday 07:00–08:00 clearly below Tuesday |
| Poor billing resolution | Billing resolves 68 % at first contact, moving 86 % | More repeat contacts for billing |
| Slow wrap-up | Two Bern A agents need twice the after-call work | Outliers in AHT per agent |
| IVR misroute | 12 % of moving calls land in the billing queue | Transfers from billing to moving |
| Thin edges of the day | Experts start at 08:00 and leave at 18:00 | High abandon on expert advice at 07:00 and 18:00 |

## Scenarios

| File | Days | What changes |
| --- | --- | --- |
| `normal-week.yaml` | 7 | Baseline |
| `outage.yaml` | 1 | Outage calls ×12 from 10:15 for 2 h; outage has priority, so all queues suffer |
| `billing-run.yaml` | 14 | Billing ×2.2 for 36 h from Monday of week two |
| `understaffed.yaml` | 7 | Three agents absent |

## Typical figures

Normal week, seed in the file: about 10,100 contacts, service level 89 %,
abandon rate 3.4 %, average handle time 6:19, occupancy 58 %, first-contact
resolution 77 %, CSAT 4.0. The plausibility test keeps each figure inside a
realistic band.
