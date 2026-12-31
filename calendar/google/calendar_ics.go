package google

import (
	"fmt"
	"strings"
	"time"

	cal "github.com/sarielhp/feral/calendar"
	"github.com/sarielhp/feral/cfg_g"

	"google.golang.org/api/calendar/v3"
)

// CalendarCheckResult details the match status between an ICS event and Google Calendar.
type CalendarCheckResult struct {
	InCalendar  bool
	ExactMatch  bool
	Discrepancy string
	Summary     string
	Event       *ICSEvent
}

// CheckICSEventInCalendar checks if ICS event(s) are already present in Google Calendar.
func (s *Service) CheckICSEventInCalendar(config *cfg_g.Config, icsData []byte) (bool, string, *ICSEvent, error) {
	res, err := s.CheckICSEventDetailed(config, icsData)
	return res.InCalendar && res.ExactMatch, res.Summary, res.Event, err
}

// CheckICSEventDetailed checks whether events are in Google Calendar, whether they match exactly,
// and records any discrepancy (e.g. rescheduled time, duration difference, or changed recurrence).
func (s *Service) CheckICSEventDetailed(config *cfg_g.Config, icsData []byte) (CalendarCheckResult, error) {
	events, err := parseAllICSEvents(string(icsData))
	if err != nil {
		return CalendarCheckResult{}, fmt.Errorf("failed to parse ICS events: %w", err)
	}
	if len(events) == 0 {
		return CalendarCheckResult{}, fmt.Errorf("no calendar events found in ICS")
	}

	primaryEvent := events[0]
	summary := primaryEvent.Summary
	if summary == "" {
		summary = "Untitled Event"
	}
	if len(events) > 1 {
		summary = fmt.Sprintf("%s (+%d more events)", summary, len(events)-1)
	}

	res := CalendarCheckResult{
		Summary: summary,
		Event:   primaryEvent,
	}

	if config == nil {
		return res, fmt.Errorf("configuration not available")
	}

	srv, err := s.getCalendarService(config)
	if err != nil {
		return res, fmt.Errorf("calendar service unavailable: %w", err)
	}

	allFound := true
	allExact := true
	var firstDiscrepancy string

	for _, ev := range events {
		existingItem, lookupErr := findExistingGoogleCalendarEvent(srv, ev)
		if lookupErr != nil {
			return res, lookupErr
		}
		if existingItem == nil {
			allFound = false
			allExact = false
			break
		}
		discrepancies := detectEventDiscrepancies(existingItem, ev)
		if len(discrepancies) > 0 {
			allExact = false
			if firstDiscrepancy == "" {
				firstDiscrepancy = strings.Join(discrepancies, "; ")
			}
		}
	}

	res.InCalendar = allFound
	res.ExactMatch = allFound && allExact
	res.Discrepancy = firstDiscrepancy
	return res, nil
}

func sanitizeGoogleTimeZone(tz string) string {
	if tz == "" {
		return detectSystemTimeZone()
	}
	if _, err := time.LoadLocation(tz); err == nil {
		return tz
	}
	if resolved := cal.ResolveTimeZone(tz); resolved != "" {
		if _, err := time.LoadLocation(resolved); err == nil {
			return resolved
		}
	}
	return detectSystemTimeZone()
}

// buildGoogleCalendarEvent constructs a Google Calendar event struct from an ICSEvent.
func buildGoogleCalendarEvent(ev *ICSEvent) *calendar.Event {
	newEvent := &calendar.Event{
		Summary:     ev.Summary,
		Description: ev.Description,
		Location:    ev.Location,
		ICalUID:     ev.UID,
		Sequence:    ev.Sequence,
	}

	tz := sanitizeGoogleTimeZone(ev.StartTimeZone)
	endTz := sanitizeGoogleTimeZone(ev.EndTimeZone)
	if endTz == "" {
		endTz = tz
	}

	if ev.IsAllDay {
		newEvent.Start = &calendar.EventDateTime{
			Date:     ev.StartParsed.Format("2006-01-02"),
			TimeZone: tz,
		}
		newEvent.End = &calendar.EventDateTime{
			Date:     ev.EndParsed.Format("2006-01-02"),
			TimeZone: endTz,
		}
	} else {
		newEvent.Start = &calendar.EventDateTime{
			DateTime: ev.StartParsed.Format(time.RFC3339),
			TimeZone: tz,
		}
		newEvent.End = &calendar.EventDateTime{
			DateTime: ev.EndParsed.Format(time.RFC3339),
			TimeZone: endTz,
		}
	}

	var recurrence []string
	if ev.RRule != "" {
		rrule := ev.RRule
		if !strings.HasPrefix(strings.ToUpper(rrule), "RRULE:") {
			rrule = "RRULE:" + rrule
		}
		recurrence = append(recurrence, rrule)
	}
	for _, rd := range ev.RDates {
		rdate := rd
		if !strings.HasPrefix(strings.ToUpper(rdate), "RDATE") {
			rdate = "RDATE:" + rdate
		}
		recurrence = append(recurrence, rdate)
	}
	for _, ex := range ev.ExDates {
		exdate := ex
		if !strings.HasPrefix(strings.ToUpper(exdate), "EXDATE") {
			exdate = "EXDATE:" + exdate
		}
		recurrence = append(recurrence, exdate)
	}
	if len(recurrence) > 0 {
		newEvent.Recurrence = recurrence
	}

	return newEvent
}

// A recurrence override shares a UID with the master. Until we can address
// individual instances, leave both untouched. A cancelled event must never
// be inserted as an ordinary meeting.
func supportedEvent(ev *ICSEvent) error {
	switch {
	case ev.RecurrenceID != "":
		return fmt.Errorf("cannot import a single recurring occurrence of %q", ev.Summary)
	case strings.EqualFold(strings.TrimSpace(ev.Status), "CANCELLED"):
		return fmt.Errorf("cannot import cancellation of %q", ev.Summary)
	}
	return nil
}

// A title and a nearby time are insufficient to authorize an edit.
func findExistingGoogleCalendarEvent(srv *calendar.Service, ev *ICSEvent) (*calendar.Event, error) {
	if err := supportedEvent(ev); err != nil {
		return nil, err
	}
	if strings.TrimSpace(ev.UID) == "" {
		return nil, fmt.Errorf("event %q has no UID", ev.Summary)
	}
	list, err := srv.Events.List("primary").ICalUID(ev.UID).Do()
	if err != nil {
		return nil, fmt.Errorf("looking up event %q: %w", ev.Summary, err)
	}
	if len(list.Items) > 1 || list.NextPageToken != "" {
		return nil, fmt.Errorf("multiple events for UID %q", ev.UID)
	}
	if len(list.Items) == 0 {
		return nil, checkNearbyEvents(srv, ev)
	}
	item := list.Items[0]
	if item == nil || item.Id == "" || item.ICalUID != ev.UID || item.RecurringEventId != "" || item.OriginalStartTime != nil {
		return nil, fmt.Errorf("event identity mismatch for %q", ev.Summary)
	}
	return item, nil
}

// A missing UID match can still be a duplicate. A nearby event is a
// reason to ask the user to check, never an object to update by title.
func checkNearbyEvents(srv *calendar.Service, ev *ICSEvent) error {
	if ev.StartParsed.IsZero() {
		return fmt.Errorf("event %q has no start time", ev.Summary)
	}
	query := srv.Events.List("primary").SingleEvents(true).
		TimeMin(ev.StartParsed.Add(-time.Hour).Format(time.RFC3339)).
		TimeMax(ev.StartParsed.Add(time.Hour).Format(time.RFC3339))
	page, err := query.Do()
	if err != nil {
		return fmt.Errorf("checking for a nearby event %q: %w", ev.Summary, err)
	}
	for _, item := range page.Items {
		if item == nil {
			return fmt.Errorf("invalid nearby event for %q", ev.Summary)
		}
		if strings.EqualFold(item.Summary, ev.Summary) {
			return fmt.Errorf("a nearby event has the same title %q but its identity differs, check the calendar before adding as new", ev.Summary)
		}
	}
	if page.NextPageToken != "" {
		return fmt.Errorf("incomplete nearby event lookup for %q", ev.Summary)
	}
	return nil
}

// A patch preserves reminders, attendees and other calendar-owned fields.
func patchEvent(srv *calendar.Service, ev *ICSEvent, existing *calendar.Event) (*calendar.Event, error) {
	if existing.Sequence > ev.Sequence {
		return nil, fmt.Errorf("event %q has a newer revision on the calendar", ev.Summary)
	}
	obj := buildGoogleCalendarEvent(ev)
	obj.ICalUID = ""
	call := srv.Events.Patch("primary", existing.Id, obj)
	if existing.Etag != "" {
		call.Header().Set("If-Match", existing.Etag)
	}
	return call.Do()
}

func insertNewICSEvent(srv *calendar.Service, ev *ICSEvent) error {
	eventObj := buildGoogleCalendarEvent(ev)
	created, err := srv.Events.Insert("primary", eventObj).Do()
	if err != nil {
		return fmt.Errorf("failed to insert event %q: %w", ev.Summary, err)
	}
	if created == nil || created.Id == "" {
		return fmt.Errorf("calendar API returned empty event for %q", ev.Summary)
	}
	fetched, err := srv.Events.Get("primary", created.Id).Do()
	if err != nil || fetched == nil {
		return fmt.Errorf("event %q inserted but failed verification query: %w", ev.Summary, err)
	}
	return nil
}

func saveOrUpdateICSEvent(srv *calendar.Service, ev *ICSEvent, existing *calendar.Event) error {
	if existing == nil {
		return insertNewICSEvent(srv, ev)
	}
	updated, err := patchEvent(srv, ev, existing)
	if err != nil {
		return fmt.Errorf("failed to update event %q: %w", ev.Summary, err)
	}
	if updated == nil || updated.Id == "" {
		return fmt.Errorf("calendar API returned empty event after updating %q", ev.Summary)
	}
	fetched, err := srv.Events.Get("primary", updated.Id).Do()
	if err != nil || fetched == nil {
		return fmt.Errorf("event %q updated but failed verification query: %w", ev.Summary, err)
	}
	return nil
}

// AddICSDataAsNew inserts event(s) from ICS data as separate new events without overwriting existing ones.
func (s *Service) AddICSDataAsNew(config *cfg_g.Config, icsData []byte) (string, error) {
	events, err := parseAllICSEvents(string(icsData))
	if err != nil {
		return "", fmt.Errorf("failed to parse ICS events: %w", err)
	}
	if len(events) == 0 {
		return "", fmt.Errorf("no calendar events found in ICS")
	}

	firstSummary := events[0].Summary
	if firstSummary == "" {
		firstSummary = "Untitled Event"
	}
	summary := firstSummary
	if len(events) > 1 {
		summary = fmt.Sprintf("%s (%d events)", firstSummary, len(events))
	}

	srv, err := s.getWritableCalendarService(config)
	if err != nil {
		return summary, fmt.Errorf("failed to load calendar service: %w", err)
	}

	for _, ev := range events {
		if err := supportedEvent(ev); err != nil {
			return summary, err
		}
	}
	for _, ev := range events {
		if err := insertNewICSEvent(srv, ev); err != nil {
			return summary, err
		}
	}
	return summary, nil
}

// AddICSDataWithVerification inserts or updates event(s) from ICS data, verifies their addition/update, and verifies there are no duplicates.
func (s *Service) AddICSDataWithVerification(config *cfg_g.Config, icsData []byte) (summary string, existed bool, verified bool, noDuplicates bool, err error) {
	events, err := parseAllICSEvents(string(icsData))
	if err != nil {
		return "", false, false, false, fmt.Errorf("failed to parse ICS events: %w", err)
	}
	if len(events) == 0 {
		return "", false, false, false, fmt.Errorf("no calendar events found in ICS")
	}

	firstSummary := events[0].Summary
	if firstSummary == "" {
		firstSummary = "Untitled Event"
	}
	summary = firstSummary
	if len(events) > 1 {
		summary = fmt.Sprintf("%s (%d events)", firstSummary, len(events))
	}

	srv, err := s.getWritableCalendarService(config)
	if err != nil {
		return summary, false, false, false, fmt.Errorf("failed to load calendar service: %w", err)
	}

	allAlreadyExisted := true
	existing := make([]*calendar.Event, len(events))
	seen := make(map[string]bool)
	for i, ev := range events {
		if seen[ev.UID] {
			return summary, false, false, false, fmt.Errorf("duplicate event UID %q", ev.UID)
		}
		seen[ev.UID] = true
		item, lookupErr := findExistingGoogleCalendarEvent(srv, ev)
		if lookupErr != nil {
			return summary, false, false, false, lookupErr
		}
		existing[i] = item
		if item == nil {
			allAlreadyExisted = false
		}
	}
	for i, ev := range events {
		if err := saveOrUpdateICSEvent(srv, ev, existing[i]); err != nil {
			return summary, existing[i] != nil, false, false, err
		}
	}
	return summary, allAlreadyExisted, true, true, nil
}
