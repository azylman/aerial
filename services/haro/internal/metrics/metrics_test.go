package metrics

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/haro/internal/model"
)

func TestRegisterHaroCollector(t *testing.T) {
	tests := []struct {
		name       string
		collector  prometheus.Collector
		wantPanics bool
	}{
		{"duplicate registration tolerated", SchedulesActive, false},
		{"duplicate restate paused gauge tolerated", RestatePausedInvocations, false},
		{"duplicate restate paused total tolerated", RestatePausedInvocationsTotal, false},
		{"conflicting descriptor panics", prometheus.NewCounterVec(
			prometheus.CounterOpts{Name: "haro_schedules_active", Help: "Conflicting help string."},
			[]string{"other_label"},
		), true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			didPanic := func() (panicked bool) {
				defer func() { panicked = recover() != nil }()
				RegisterHaroCollector(tc.collector)
				return false
			}()
			assert.Equal(t, tc.wantPanics, didPanic)
		})
	}
}

func TestSeededSeries(t *testing.T) {
	mfs, err := prometheus.DefaultGatherer.Gather()
	require.NoError(t, err, "Gather()")
	families := make(map[string]*dto.MetricFamily, len(mfs))
	for _, mf := range mfs {
		families[mf.GetName()] = mf
	}
	tests := []struct {
		name       string
		familyName string
		labels     map[string]string
	}{
		{"gauge cron", "haro_schedules_active", map[string]string{"schedule_type": model.ScheduleTypeCron}},
		{"gauge event watch", "haro_schedules_active", map[string]string{"schedule_type": model.ScheduleTypeEventWatch}},
		{"gauge heartbeat", "haro_schedules_active", map[string]string{"schedule_type": model.ScheduleTypeHeartbeat}},
		{"gauge one shot", "haro_schedules_active", map[string]string{"schedule_type": model.ScheduleTypeOneShot}},
		{"counter cron completed", "haro_schedule_runs_total", map[string]string{"schedule_type": model.ScheduleTypeCron, "status": model.StatusCompleted}},
		{"counter cron failed", "haro_schedule_runs_total", map[string]string{"schedule_type": model.ScheduleTypeCron, "status": model.StatusFailed}},
		{"counter cron skipped active", "haro_schedule_runs_total", map[string]string{"schedule_type": model.ScheduleTypeCron, "status": model.StatusSkippedActive}},
		{"counter cron stale", "haro_schedule_runs_total", map[string]string{"schedule_type": model.ScheduleTypeCron, "status": model.StatusStale}},
		{"counter event watch completed", "haro_schedule_runs_total", map[string]string{"schedule_type": model.ScheduleTypeEventWatch, "status": model.StatusCompleted}},
		{"counter event watch failed", "haro_schedule_runs_total", map[string]string{"schedule_type": model.ScheduleTypeEventWatch, "status": model.StatusFailed}},
		{"counter event watch skipped active", "haro_schedule_runs_total", map[string]string{"schedule_type": model.ScheduleTypeEventWatch, "status": model.StatusSkippedActive}},
		{"counter event watch stale", "haro_schedule_runs_total", map[string]string{"schedule_type": model.ScheduleTypeEventWatch, "status": model.StatusStale}},
		{"counter heartbeat completed", "haro_schedule_runs_total", map[string]string{"schedule_type": model.ScheduleTypeHeartbeat, "status": model.StatusCompleted}},
		{"counter heartbeat failed", "haro_schedule_runs_total", map[string]string{"schedule_type": model.ScheduleTypeHeartbeat, "status": model.StatusFailed}},
		{"counter heartbeat skipped active", "haro_schedule_runs_total", map[string]string{"schedule_type": model.ScheduleTypeHeartbeat, "status": model.StatusSkippedActive}},
		{"counter heartbeat stale", "haro_schedule_runs_total", map[string]string{"schedule_type": model.ScheduleTypeHeartbeat, "status": model.StatusStale}},
		{"counter one shot completed", "haro_schedule_runs_total", map[string]string{"schedule_type": model.ScheduleTypeOneShot, "status": model.StatusCompleted}},
		{"counter one shot failed", "haro_schedule_runs_total", map[string]string{"schedule_type": model.ScheduleTypeOneShot, "status": model.StatusFailed}},
		{"counter one shot skipped active", "haro_schedule_runs_total", map[string]string{"schedule_type": model.ScheduleTypeOneShot, "status": model.StatusSkippedActive}},
		{"counter one shot stale", "haro_schedule_runs_total", map[string]string{"schedule_type": model.ScheduleTypeOneShot, "status": model.StatusStale}},
		{"histogram cron", "haro_schedule_dispatch_duration_seconds", map[string]string{"schedule_type": model.ScheduleTypeCron}},
		{"histogram event watch", "haro_schedule_dispatch_duration_seconds", map[string]string{"schedule_type": model.ScheduleTypeEventWatch}},
		{"histogram heartbeat", "haro_schedule_dispatch_duration_seconds", map[string]string{"schedule_type": model.ScheduleTypeHeartbeat}},
		{"histogram one shot", "haro_schedule_dispatch_duration_seconds", map[string]string{"schedule_type": model.ScheduleTypeOneShot}},
		{"gauge restate paused total", "aerial_restate_paused_invocations_total", map[string]string{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mf, ok := families[tc.familyName]
			require.True(t, ok, "family %s not gathered (init seeding missing?)", tc.familyName)
			found := false
			for _, m := range mf.GetMetric() {
				if len(m.GetLabel()) != len(tc.labels) {
					continue
				}
				match := true
				for _, lp := range m.GetLabel() {
					if tc.labels[lp.GetName()] != lp.GetValue() {
						match = false
						break
					}
				}
				if match {
					found = true
					break
				}
			}
			assert.True(t, found, "%s%v not seeded", tc.familyName, tc.labels)
		})
	}
}

func TestRecordScheduleRun(t *testing.T) {
	tests := []struct {
		name         string
		scheduleType string
		status       string
	}{
		{"cron completed", model.ScheduleTypeCron, model.StatusCompleted},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			before := testutil.ToFloat64(ScheduleRunsTotal.WithLabelValues(tc.scheduleType, tc.status))
			RecordScheduleRun(tc.scheduleType, tc.status)
			assert.Equal(t, before+1, testutil.ToFloat64(ScheduleRunsTotal.WithLabelValues(tc.scheduleType, tc.status)), "ScheduleRunsTotal(%q, %q)", tc.scheduleType, tc.status)
		})
	}
}

func TestRecordScheduleDispatchDuration(t *testing.T) {
	tests := []struct {
		name         string
		scheduleType string
		observation  float64
	}{
		{"dispatch observation recorded", model.ScheduleTypeCron, 0.42},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			hist, ok := ScheduleDispatchDurationSeconds.WithLabelValues(tc.scheduleType).(prometheus.Histogram)
			require.True(t, ok, "ScheduleDispatchDurationSeconds(%q) is not a prometheus.Histogram", tc.scheduleType)
			var before dto.Metric
			require.NoError(t, hist.Write(&before), "hist.Write()")
			RecordScheduleDispatchDuration(tc.scheduleType, tc.observation)
			var after dto.Metric
			require.NoError(t, hist.Write(&after), "hist.Write()")
			assert.Equal(t, before.GetHistogram().GetSampleCount()+1, after.GetHistogram().GetSampleCount(), "one observation must be recorded")
			assert.InDelta(t, before.GetHistogram().GetSampleSum()+tc.observation, after.GetHistogram().GetSampleSum(), 1e-9, "observation value must be recorded")
		})
	}
}

func TestRestatePausedInvocations(t *testing.T) {
	t.Cleanup(func() {
		RestatePausedInvocations.Reset()
		RestatePausedInvocationsTotal.Set(0)
	})

	RestatePausedInvocations.Reset()
	RestatePausedInvocations.WithLabelValues("ThreadSession").Set(2)
	RestatePausedInvocationsTotal.Set(2)

	assert.InDelta(t, 2, testutil.ToFloat64(RestatePausedInvocations.WithLabelValues("ThreadSession")), 1e-9)
	assert.InDelta(t, 2, testutil.ToFloat64(RestatePausedInvocationsTotal), 1e-9)

	RestatePausedInvocations.Reset()
	RestatePausedInvocationsTotal.Set(0)
	assert.InDelta(t, 0, testutil.ToFloat64(RestatePausedInvocationsTotal), 1e-9)
}
