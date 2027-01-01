package policy

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
)

const (
	TTLLabel                = "opsguard.io/ttl"
	BusinessHoursAnnotation = "opsguard.io/business-hours"
	LastActiveAnnotation    = "opsguard.io/last-active"
)

var protectedNamespaces = map[string]struct{}{"kube-system": {}, "kube-public": {}, "kube-node-lease": {}, "default": {}, "argocd": {}, "opsguard-system": {}}

func ParseTTL(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if strings.HasSuffix(s, "d") {
		rawDays := strings.TrimSuffix(s, "d")
		days, err := strconv.ParseInt(rawDays, 10, 64)
		if err != nil || days <= 0 || days > math.MaxInt64/int64(24*time.Hour) {
			return 0, fmt.Errorf("invalid positive day TTL %q", s)
		}
		return time.Duration(days) * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("invalid positive TTL %q", s)
	}
	return d, nil
}

// InBusinessHours checks whether `now` falls inside a weekday business-hours window
// formatted as "HH:MM-HH:MM" (UTC) or "HH:MM-HH:MM@IANA/Timezone" (e.g. "09:00-18:00@Europe/Istanbul").
func InBusinessHours(spec string, now time.Time) (bool, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return false, nil
	}
	windowPart := spec
	loc := time.UTC
	if idx := strings.Index(spec, "@"); idx >= 0 {
		windowPart = strings.TrimSpace(spec[:idx])
		tz := strings.TrimSpace(spec[idx+1:])
		if tz != "" {
			loaded, err := time.LoadLocation(tz)
			if err != nil {
				return false, fmt.Errorf("invalid business-hours timezone %q: %w", tz, err)
			}
			loc = loaded
		}
	}
	parts := strings.Split(windowPart, "-")
	if len(parts) != 2 {
		return false, fmt.Errorf("invalid business-hours window %q (want HH:MM-HH:MM)", windowPart)
	}
	start, err := parseClockMinutes(parts[0])
	if err != nil {
		return false, err
	}
	end, err := parseClockMinutes(parts[1])
	if err != nil {
		return false, err
	}
	if end <= start {
		return false, fmt.Errorf("business-hours end must be after start in %q", windowPart)
	}
	local := now.In(loc)
	if local.Weekday() == time.Saturday || local.Weekday() == time.Sunday {
		return false, nil
	}
	mins := local.Hour()*60 + local.Minute()
	return mins >= start && mins < end, nil
}

func parseClockMinutes(hhmm string) (int, error) {
	t, err := time.Parse("15:04", strings.TrimSpace(hhmm))
	if err != nil {
		return 0, fmt.Errorf("invalid clock time %q: %w", hhmm, err)
	}
	return t.Hour()*60 + t.Minute(), nil
}

// RecentlyActive returns true if the resource has an `opsguard.io/last-active` RFC3339
// annotation whose timestamp + ttl is still in the future relative to `now`.
func RecentlyActive(annotations map[string]string, ttl time.Duration, now time.Time) bool {
	raw := strings.TrimSpace(annotations[LastActiveAnnotation])
	if raw == "" || ttl <= 0 {
		return false
	}
	last, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return false
	}
	return now.Before(last.Add(ttl))
}

func ProtectedNamespace(name string) bool { _, ok := protectedNamespaces[name]; return ok }

func Production(labels map[string]string) bool {
	return strings.EqualFold(labels["env"], "prod") || strings.EqualFold(labels["environment"], "prod") || strings.EqualFold(labels["opsguard.io/env"], "prod")
}

func MissingResources(d *appsv1.Deployment) bool {
	if d == nil {
		return false
	}
	for _, c := range d.Spec.Template.Spec.Containers {
		if c.Resources.Requests == nil || c.Resources.Limits == nil {
			return true
		}
		for _, r := range []corev1.ResourceName{corev1.ResourceCPU, corev1.ResourceMemory} {
			if _, ok := c.Resources.Requests[r]; !ok {
				return true
			}
			if _, ok := c.Resources.Limits[r]; !ok {
				return true
			}
		}
	}
	return false
}
