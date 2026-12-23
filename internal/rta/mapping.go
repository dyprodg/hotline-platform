package rta

import (
	"github.com/dyprodg/hotline-platform/internal/ops/api"
	"github.com/dyprodg/hotline-platform/internal/wfm"
)

// IsProductiveActivity reports whether a planned activity counts toward
// scheduled productive time (on queue or written block).
func IsProductiveActivity(kind wfm.ActivityKind) bool {
	return kind == wfm.ActivityOnQueue || kind == wfm.ActivityWritten
}

// IsProductiveActual reports whether an observed ACD state counts toward
// actual productive time.
func IsProductiveActual(presence api.Presence, routing api.RoutingStatus) bool {
	if presence != api.PresenceOnQueue {
		return false
	}
	switch routing {
	case api.RoutingIdle, api.RoutingInteracting, api.RoutingACW:
		return true
	default:
		return false
	}
}

// IsScheduledShiftActivity reports whether kind represents an active worked
// shift activity (excluding unscheduled empty gaps, sick, and vacation).
func IsScheduledShiftActivity(kind wfm.ActivityKind) bool {
	return kind != "" && kind != wfm.ActivitySick && kind != wfm.ActivityVacation
}

// MatchesSchedule checks whether an agent's actual ACD state adheres to their
// planned wfm.ActivityKind according to the v4 adherence mapping table.
func MatchesSchedule(planned wfm.ActivityKind, actualPresence api.Presence, actualRouting api.RoutingStatus, onWrittenQueue bool) bool {
	switch planned {
	case wfm.ActivityOnQueue:
		return IsProductiveActual(actualPresence, actualRouting)
	case wfm.ActivityWritten:
		return actualPresence == api.PresenceOnQueue && onWrittenQueue
	case wfm.ActivityBreak, wfm.ActivityLunch:
		return actualPresence == api.PresenceBreak || actualPresence == api.PresenceMeal
	case wfm.ActivityTraining:
		return actualPresence == api.PresenceTraining
	case wfm.ActivityMeeting:
		return actualPresence == api.PresenceMeeting
	case "", wfm.ActivitySick, wfm.ActivityVacation:
		return actualPresence == api.PresenceOffline
	default:
		return false
	}
}

// ClassifySeverity assigns the appropriate adherence severity for a single
// aligned interval given the planned activity, previous planned activity,
// actual ACD state, and whether the interval lies at the end of a shift.
func ClassifySeverity(
	planned wfm.ActivityKind,
	prevPlanned wfm.ActivityKind,
	actualPresence api.Presence,
	actualRouting api.RoutingStatus,
	onWrittenQueue bool,
	isShiftEnd bool,
) Severity {
	if MatchesSchedule(planned, actualPresence, actualRouting, onWrittenQueue) {
		return SeverityInAdherence
	}

	// Working outside any scheduled shift window counts as overtime.
	if !IsScheduledShiftActivity(planned) && actualPresence != api.PresenceOffline {
		return SeverityOvertime
	}

	// Offline during a scheduled shift.
	if IsScheduledShiftActivity(planned) && actualPresence == api.PresenceOffline {
		if !IsScheduledShiftActivity(prevPlanned) {
			return SeverityLateLogin
		}
		if isShiftEnd {
			return SeverityEarlyLogout
		}
		return SeverityOfflineDuringShift
	}

	// Still on break/meal after a scheduled break or lunch ended.
	if (prevPlanned == wfm.ActivityBreak || prevPlanned == wfm.ActivityLunch) &&
		IsProductiveActivity(planned) &&
		(actualPresence == api.PresenceBreak || actualPresence == api.PresenceMeal) {
		return SeverityLateBreakReturn
	}

	return SeverityUnscheduledAux
}
