package period_test

import (
	"time"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	"github.com/kubecloudscaler/kubecloudscaler/pkg/period"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/utils/ptr"
)

// fakeClock implements period.Clock with a fixed time for deterministic testing.
type fakeClock struct {
	now time.Time
}

func (f fakeClock) Now() time.Time { return f.now }

var _ = Describe("Period Activation (IsActive with time injection)", func() {

	// Helper to build a recurring ScalerPeriod.
	// All recurring periods default to UTC timezone for deterministic tests.
	makeRecurring := func(days []common.DayOfWeek, start, end string, opts ...func(*common.RecurringPeriod)) *common.ScalerPeriod {
		rp := &common.RecurringPeriod{
			Days:      days,
			StartTime: start,
			EndTime:   end,
			Timezone:  ptr.To("UTC"),
		}
		for _, o := range opts {
			o(rp)
		}
		return &common.ScalerPeriod{
			Type:        common.PeriodTypeDown,
			Time:        common.TimePeriod{Recurring: rp},
			MinReplicas: ptr.To(int32(1)),
			MaxReplicas: ptr.To(int32(5)),
		}
	}

	// Helper to build a fixed ScalerPeriod.
	// All fixed periods default to UTC timezone for deterministic tests.
	makeFixed := func(end string, opts ...func(*common.FixedPeriod)) *common.ScalerPeriod {
		fp := &common.FixedPeriod{
			StartTime: "2026-03-09 08:00:00",
			EndTime:   end,
			Timezone:  ptr.To("UTC"),
		}
		for _, o := range opts {
			o(fp)
		}
		return &common.ScalerPeriod{
			Type:        common.PeriodTypeUp,
			Time:        common.TimePeriod{Fixed: fp},
			MinReplicas: ptr.To(int32(1)),
			MaxReplicas: ptr.To(int32(5)),
		}
	}

	withReverse := func(rp *common.RecurringPeriod) { rp.Reverse = ptr.To(true) }
	withOnce := func(rp *common.RecurringPeriod) { rp.Once = ptr.To(true) }
	withTimezone := func(tz string) func(*common.RecurringPeriod) {
		return func(rp *common.RecurringPeriod) { rp.Timezone = ptr.To(tz) }
	}
	withFixedTimezone := func(tz string) func(*common.FixedPeriod) {
		return func(fp *common.FixedPeriod) { fp.Timezone = ptr.To(tz) }
	}
	withFixedOnce := func(fp *common.FixedPeriod) { fp.Once = ptr.To(true) }

	type testCase struct {
		name     string
		now      time.Time
		period   *common.ScalerPeriod
		expected bool
	}

	// UTC location for building test times.
	utc := time.UTC

	// Monday 2026-03-09 in UTC
	monday := func(h int) time.Time {
		return time.Date(2026, 3, 9, h, 0, 0, 0, utc)
	}
	// Tuesday 2026-03-10 in UTC
	tuesday := func(h int) time.Time {
		return time.Date(2026, 3, 10, h, 0, 0, 0, utc)
	}

	DescribeTable("recurring period activation",
		func(tc testCase) {
			clock := fakeClock{now: tc.now}
			result, err := period.NewWithClock(tc.period, clock)
			Expect(err).ToNot(HaveOccurred())
			Expect(result.IsActive).To(Equal(tc.expected), "expected IsActive=%v for %s", tc.expected, tc.name)
		},

		// 1. Recurring period active during the window
		Entry("active during window (Mon 10:00, window 08:00-18:00 on Mon)", testCase{
			name:     "active-during-window",
			now:      monday(10),
			period:   makeRecurring([]common.DayOfWeek{common.DayMonday}, "08:00", "18:00"),
			expected: true,
		}),

		// 2. Recurring period inactive outside the window (before start)
		Entry("inactive before window (Mon 07:00, window 08:00-18:00)", testCase{
			name:     "inactive-before-window",
			now:      monday(7),
			period:   makeRecurring([]common.DayOfWeek{common.DayMonday}, "08:00", "18:00"),
			expected: false,
		}),

		// Recurring period inactive outside the window (after end)
		Entry("inactive after window (Mon 19:00, window 08:00-18:00)", testCase{
			name:     "inactive-after-window",
			now:      monday(19),
			period:   makeRecurring([]common.DayOfWeek{common.DayMonday}, "08:00", "18:00"),
			expected: false,
		}),

		// 3. Recurring period inactive on wrong day
		Entry("inactive on wrong day (Tue, window only Mon)", testCase{
			name:     "inactive-wrong-day",
			now:      tuesday(10),
			period:   makeRecurring([]common.DayOfWeek{common.DayMonday}, "08:00", "18:00"),
			expected: false,
		}),

		// 11. "all" day keyword — active any day
		Entry("all days active (Mon 10:00, days=all)", testCase{
			name:     "all-days-mon",
			now:      monday(10),
			period:   makeRecurring([]common.DayOfWeek{common.DayAll}, "08:00", "18:00"),
			expected: true,
		}),
		Entry("all days active (Tue 10:00, days=all)", testCase{
			name:     "all-days-tue",
			now:      tuesday(10),
			period:   makeRecurring([]common.DayOfWeek{common.DayAll}, "08:00", "18:00"),
			expected: true,
		}),

		// 9. Reverse period behavior
		Entry("reverse: inactive during normal window (Mon 10:00)", testCase{
			name:     "reverse-inactive-during-window",
			now:      monday(10),
			period:   makeRecurring([]common.DayOfWeek{common.DayMonday}, "08:00", "18:00", withReverse),
			expected: false,
		}),
		Entry("reverse: active outside normal window (Mon 07:00)", testCase{
			name:     "reverse-active-before-window",
			now:      monday(7),
			period:   makeRecurring([]common.DayOfWeek{common.DayMonday}, "08:00", "18:00", withReverse),
			expected: true,
		}),
		Entry("reverse: active after normal window (Mon 19:00)", testCase{
			name:     "reverse-active-after-window",
			now:      monday(19),
			period:   makeRecurring([]common.DayOfWeek{common.DayMonday}, "08:00", "18:00", withReverse),
			expected: true,
		}),

		// 12. Edge cases: exactly at start time and exactly at end time
		// Recurring windows are half-open [start, next minute): start is inclusive.
		Entry("exactly at start time (Mon 08:00:00)", testCase{
			name:     "exactly-at-start",
			now:      monday(8),
			period:   makeRecurring([]common.DayOfWeek{common.DayMonday}, "08:00", "18:00"),
			expected: true,
		}),
		// End time 18:00 covers the whole 18:00 minute; now=18:00:00 is inside [08:00, 18:01).
		Entry("exactly at end time (Mon 18:00:00, endTime inclusive of that minute)", testCase{
			name:     "exactly-at-end",
			now:      monday(18),
			period:   makeRecurring([]common.DayOfWeek{common.DayMonday}, "08:00", "18:00"),
			expected: true,
		}),
		// One second after start => active
		Entry("one second after start (Mon 08:00:01)", testCase{
			name: "one-second-after-start",
			now:  time.Date(2026, 3, 9, 8, 0, 1, 0, utc),
			period: makeRecurring(
				[]common.DayOfWeek{common.DayMonday}, "08:00", "18:00",
			),
			expected: true,
		}),

		// Multiple days in the list
		Entry("multiple days list, matching (Wed 12:00)", testCase{
			name: "multi-day-match",
			now:  time.Date(2026, 3, 11, 12, 0, 0, 0, utc), // Wednesday
			period: makeRecurring(
				[]common.DayOfWeek{common.DayMonday, common.DayWednesday, common.DayFriday},
				"08:00", "18:00",
			),
			expected: true,
		}),
		Entry("multiple days list, not matching (Thu 12:00)", testCase{
			name: "multi-day-no-match",
			now:  time.Date(2026, 3, 12, 12, 0, 0, 0, utc), // Thursday
			period: makeRecurring(
				[]common.DayOfWeek{common.DayMonday, common.DayWednesday, common.DayFriday},
				"08:00", "18:00",
			),
			expected: false,
		}),

		// EndTime 00:00 is treated as 23:59 plus one minute, so the window runs until the exclusive bound at midnight.
		Entry("endTime 00:00 means end of day, active at 22:00", testCase{
			name:     "end-midnight-active",
			now:      monday(22),
			period:   makeRecurring([]common.DayOfWeek{common.DayMonday}, "08:00", "00:00"),
			expected: true,
		}),
		Entry("endTime 00:00 still active at Mon 23:59:59.999999999", testCase{
			name:     "end-midnight-last-instant",
			now:      time.Date(2026, 3, 9, 23, 59, 59, 999999999, utc),
			period:   makeRecurring([]common.DayOfWeek{common.DayMonday}, "08:00", "00:00"),
			expected: true,
		}),

		// End minute is fully covered: the last nanosecond of 18:00 is active
		Entry("active at last instant of end minute (Mon 18:00:59.999999999)", testCase{
			name:     "end-minute-last-instant",
			now:      time.Date(2026, 3, 9, 18, 0, 59, 999999999, utc),
			period:   makeRecurring([]common.DayOfWeek{common.DayMonday}, "08:00", "18:00"),
			expected: true,
		}),

		// Full-day window 00:00-00:00 covers [00:00, next midnight)
		Entry("full-day active exactly at start (Mon 00:00:00)", testCase{
			name:     "full-day-start",
			now:      monday(0),
			period:   makeRecurring([]common.DayOfWeek{common.DayMonday}, "00:00", "00:00"),
			expected: true,
		}),
		Entry("full-day active at last second (Mon 23:59:59.5)", testCase{
			name:     "full-day-last-second",
			now:      time.Date(2026, 3, 9, 23, 59, 59, 500000000, utc),
			period:   makeRecurring([]common.DayOfWeek{common.DayMonday}, "00:00", "00:00"),
			expected: true,
		}),
		Entry("Monday full-day inactive at Tue 00:00:00", testCase{
			name:     "full-day-next-day",
			now:      tuesday(0),
			period:   makeRecurring([]common.DayOfWeek{common.DayMonday}, "00:00", "00:00"),
			expected: false,
		}),

		// Sunday handling (index 7 mapped to 0)
		Entry("Sunday period active on Sunday", testCase{
			name: "sunday-active",
			now:  time.Date(2026, 3, 8, 12, 0, 0, 0, utc), // Sunday
			period: makeRecurring(
				[]common.DayOfWeek{common.DaySunday}, "08:00", "18:00",
			),
			expected: true,
		}),
		Entry("Sunday period inactive on Monday", testCase{
			name: "sunday-inactive-on-monday",
			now:  monday(12),
			period: makeRecurring(
				[]common.DayOfWeek{common.DaySunday}, "08:00", "18:00",
			),
			expected: false,
		}),
	)

	DescribeTable("fixed period activation",
		func(tc testCase) {
			clock := fakeClock{now: tc.now}
			result, err := period.NewWithClock(tc.period, clock)
			Expect(err).ToNot(HaveOccurred())
			Expect(result.IsActive).To(Equal(tc.expected), "expected IsActive=%v for %s", tc.expected, tc.name)
		},

		// 4. Fixed period active during window
		Entry("fixed active during window", testCase{
			name:     "fixed-active",
			now:      time.Date(2026, 3, 9, 14, 0, 0, 0, utc),
			period:   makeFixed("2026-03-09 18:00:00"),
			expected: true,
		}),

		// 5. Fixed period inactive before start
		Entry("fixed inactive before start", testCase{
			name:     "fixed-before-start",
			now:      time.Date(2026, 3, 9, 6, 0, 0, 0, utc),
			period:   makeFixed("2026-03-09 18:00:00"),
			expected: false,
		}),

		// 6. Fixed period inactive after end
		Entry("fixed inactive after end", testCase{
			name:     "fixed-after-end",
			now:      time.Date(2026, 3, 9, 19, 0, 0, 0, utc),
			period:   makeFixed("2026-03-09 18:00:00"),
			expected: false,
		}),

		// Fixed period spanning multiple days
		Entry("fixed multi-day active on second day", testCase{
			name:     "fixed-multi-day-active",
			now:      time.Date(2026, 3, 10, 10, 0, 0, 0, utc),
			period:   makeFixed("2026-03-10 18:00:00"),
			expected: true,
		}),

		// Fixed with timezone
		Entry("fixed with timezone active", testCase{
			name: "fixed-tz-active",
			// 14:00 UTC = 15:00 Europe/Paris (CET +1)
			now:      time.Date(2026, 3, 9, 14, 0, 0, 0, utc),
			period:   makeFixed("2026-03-09 18:00:00", withFixedTimezone("Europe/Paris")),
			expected: true,
		}),

		// Fixed period exactly at start (After is strict => false)
		Entry("fixed exactly at start", testCase{
			name:     "fixed-exactly-start",
			now:      time.Date(2026, 3, 9, 8, 0, 0, 0, utc),
			period:   makeFixed("2026-03-09 18:00:00"),
			expected: false,
		}),

		// Fixed periods get no end-minute offset: end is exclusive at the exact second
		Entry("fixed active just before end", testCase{
			name:     "fixed-just-before-end",
			now:      time.Date(2026, 3, 9, 17, 59, 59, 999000000, utc),
			period:   makeFixed("2026-03-09 18:00:00"),
			expected: true,
		}),
		Entry("fixed exactly at end", testCase{
			name:     "fixed-exactly-end",
			now:      time.Date(2026, 3, 9, 18, 0, 0, 0, utc),
			period:   makeFixed("2026-03-09 18:00:00"),
			expected: false,
		}),
	)

	DescribeTable("once flag propagation",
		func(tc testCase) {
			clock := fakeClock{now: tc.now}
			result, err := period.NewWithClock(tc.period, clock)
			Expect(err).ToNot(HaveOccurred())
			Expect(result.IsActive).To(Equal(tc.expected))
		},

		// 8. Once period behavior — once flag is propagated; IsActive still determined by time
		Entry("recurring once active during window", testCase{
			name:     "once-active",
			now:      monday(10),
			period:   makeRecurring([]common.DayOfWeek{common.DayMonday}, "08:00", "18:00", withOnce),
			expected: true,
		}),
		Entry("recurring once inactive outside window", testCase{
			name:     "once-inactive",
			now:      monday(7),
			period:   makeRecurring([]common.DayOfWeek{common.DayMonday}, "08:00", "18:00", withOnce),
			expected: false,
		}),
	)

	Describe("once flag value on result", func() {
		It("should propagate once=true to result", func() {
			clock := fakeClock{now: monday(10)}
			sp := makeRecurring([]common.DayOfWeek{common.DayMonday}, "08:00", "18:00", withOnce)
			result, err := period.NewWithClock(sp, clock)
			Expect(err).ToNot(HaveOccurred())
			Expect(result.Once).ToNot(BeNil())
			Expect(*result.Once).To(BeTrue())
		})

		It("should propagate once=false to result", func() {
			clock := fakeClock{now: monday(10)}
			rp := &common.RecurringPeriod{
				Days:      []common.DayOfWeek{common.DayMonday},
				StartTime: "08:00",
				EndTime:   "18:00",
				Once:      ptr.To(false),
				Timezone:  ptr.To("UTC"),
			}
			sp := &common.ScalerPeriod{
				Type:        common.PeriodTypeDown,
				Time:        common.TimePeriod{Recurring: rp},
				MinReplicas: ptr.To(int32(1)),
				MaxReplicas: ptr.To(int32(5)),
			}
			result, err := period.NewWithClock(sp, clock)
			Expect(err).ToNot(HaveOccurred())
			Expect(result.Once).ToNot(BeNil())
			Expect(*result.Once).To(BeFalse())
		})

		It("should propagate fixed once=true to result", func() {
			clock := fakeClock{now: time.Date(2026, 3, 9, 10, 0, 0, 0, utc)}
			sp := makeFixed("2026-03-09 18:00:00", withFixedOnce)
			result, err := period.NewWithClock(sp, clock)
			Expect(err).ToNot(HaveOccurred())
			Expect(result.Once).ToNot(BeNil())
			Expect(*result.Once).To(BeTrue())
		})
	})

	DescribeTable("timezone handling",
		func(tc testCase) {
			clock := fakeClock{now: tc.now}
			result, err := period.NewWithClock(tc.period, clock)
			Expect(err).ToNot(HaveOccurred())
			Expect(result.IsActive).To(Equal(tc.expected), "expected IsActive=%v for %s", tc.expected, tc.name)
		},

		// 10. Timezone handling
		// Window 08:00-18:00 Europe/Paris. At 09:00 UTC = 10:00 Paris => active
		Entry("timezone Europe/Paris active (09:00 UTC = 10:00 Paris)", testCase{
			name: "tz-paris-active",
			now:  time.Date(2026, 1, 15, 9, 0, 0, 0, utc), // Thu, Jan
			period: makeRecurring(
				[]common.DayOfWeek{common.DayThursday}, "08:00", "18:00",
				withTimezone("Europe/Paris"),
			),
			expected: true,
		}),
		// Window 08:00-18:00 Europe/Paris. At 06:00 UTC = 07:00 Paris => inactive
		Entry("timezone Europe/Paris inactive (06:00 UTC = 07:00 Paris)", testCase{
			name: "tz-paris-inactive",
			now:  time.Date(2026, 1, 15, 6, 0, 0, 0, utc), // Thu
			period: makeRecurring(
				[]common.DayOfWeek{common.DayThursday}, "08:00", "18:00",
				withTimezone("Europe/Paris"),
			),
			expected: false,
		}),
		// Timezone can shift the day: 23:30 UTC on Monday = 00:30 Tue in Paris
		// Period on Tuesday 00:00-06:00 Paris => now is 00:30 Paris Tue => active
		// Note: endTime 00:00 is converted to 23:59, so we use 00:01 start.
		Entry("timezone shifts day boundary (23:30 UTC Mon = 00:30 Tue Paris)", testCase{
			name: "tz-day-shift",
			now:  time.Date(2026, 1, 12, 23, 30, 0, 0, utc), // Mon UTC => Tue Paris
			period: makeRecurring(
				[]common.DayOfWeek{common.DayTuesday}, "00:01", "06:00",
				withTimezone("Europe/Paris"),
			),
			expected: true,
		}),

		// US timezone: 08:00-18:00 America/New_York
		// 20:00 UTC on Mon = 15:00 ET => active
		Entry("timezone America/New_York active (20:00 UTC = 15:00 ET)", testCase{
			name: "tz-ny-active",
			now:  time.Date(2026, 1, 12, 20, 0, 0, 0, utc), // Mon
			period: makeRecurring(
				[]common.DayOfWeek{common.DayMonday}, "08:00", "18:00",
				withTimezone("America/New_York"),
			),
			expected: true,
		}),
	)

	Describe("overnight recurring period (start > end) returns error", func() {
		// The code explicitly does NOT support overnight periods for recurring.
		// startTime > endTime => ErrStartAfterEnd
		It("should return ErrStartAfterEnd for 22:00-06:00", func() {
			clock := fakeClock{now: monday(23)}
			sp := makeRecurring([]common.DayOfWeek{common.DayMonday}, "22:00", "06:00")
			_, err := period.NewWithClock(sp, clock)
			Expect(err).To(Equal(period.ErrStartAfterEnd))
		})
	})

	Describe("reverse as overnight workaround", func() {
		// To achieve 22:00-07:00 effect, use reverse on 07:00-22:00
		// reverse=true: isActive = !( !Before(07:00) && Before(22:01:00) )
		// At 23:00 Mon: inside daytime window is false => reversed=true
		// At 02:00 Mon: before 07:00 => normal=false => reversed=true
		// At 10:00 Mon: inside [07:00, 22:01) => normal=true => reversed=false

		DescribeTable("reverse simulates overnight",
			func(tc testCase) {
				clock := fakeClock{now: tc.now}
				result, err := period.NewWithClock(tc.period, clock)
				Expect(err).ToNot(HaveOccurred())
				Expect(result.IsActive).To(Equal(tc.expected), "expected IsActive=%v for %s", tc.expected, tc.name)
			},

			// 7. Overnight via reverse: 07:00-22:00 reverse=true => active outside 07:00-22:00
			Entry("reverse overnight: active at 23:00", testCase{
				name: "reverse-overnight-23",
				now:  monday(23),
				period: makeRecurring(
					[]common.DayOfWeek{common.DayMonday}, "07:00", "22:00", withReverse,
				),
				expected: true,
			}),
			Entry("reverse overnight: active at 02:00", testCase{
				name: "reverse-overnight-02",
				now:  monday(2),
				period: makeRecurring(
					[]common.DayOfWeek{common.DayMonday}, "07:00", "22:00", withReverse,
				),
				expected: true,
			}),
			Entry("reverse overnight: inactive at 10:00 (inside daytime window)", testCase{
				name: "reverse-overnight-10",
				now:  monday(10),
				period: makeRecurring(
					[]common.DayOfWeek{common.DayMonday}, "07:00", "22:00", withReverse,
				),
				expected: false,
			}),
			Entry("reverse overnight: inactive exactly at start (Mon 07:00:00)", testCase{
				name: "reverse-overnight-exact-start",
				now:  monday(7),
				period: makeRecurring(
					[]common.DayOfWeek{common.DayMonday}, "07:00", "22:00", withReverse,
				),
				expected: false,
			}),
			Entry("reverse overnight: inactive at last instant of end minute (Mon 22:00:59.999)", testCase{
				name: "reverse-overnight-end-minute",
				now:  time.Date(2026, 3, 9, 22, 0, 59, 999000000, utc),
				period: makeRecurring(
					[]common.DayOfWeek{common.DayMonday}, "07:00", "22:00", withReverse,
				),
				expected: false,
			}),
			Entry("reverse overnight: active at next-minute bound (Mon 22:01:00)", testCase{
				name: "reverse-overnight-next-minute",
				now:  time.Date(2026, 3, 9, 22, 1, 0, 0, utc),
				period: makeRecurring(
					[]common.DayOfWeek{common.DayMonday}, "07:00", "22:00", withReverse,
				),
				expected: true,
			}),
		)
	})

	Describe("start and end time boundaries", func() {
		It("should set correct StartTime and EndTime on the result", func() {
			clock := fakeClock{now: monday(12)}
			sp := makeRecurring([]common.DayOfWeek{common.DayMonday}, "08:30", "17:45")
			result, err := period.NewWithClock(sp, clock)
			Expect(err).ToNot(HaveOccurred())

			// StartTime should be 2026-03-09 08:30:00 UTC
			Expect(result.StartTime.Hour()).To(Equal(8))
			Expect(result.StartTime.Minute()).To(Equal(30))
			// EndTime is the exclusive next-minute bound: 2026-03-09 17:46:00 UTC
			Expect(result.EndTime.Hour()).To(Equal(17))
			Expect(result.EndTime.Minute()).To(Equal(46))
			Expect(result.EndTime.Second()).To(Equal(0))
		})
	})

	DescribeTable("back-to-back recurring periods stay contiguous",
		func(firstStart, firstEnd, secondStart, secondEnd string, now time.Time, firstActive, secondActive bool) {
			clock := fakeClock{now: now}
			first, err := period.NewWithClock(makeRecurring([]common.DayOfWeek{common.DayAll}, firstStart, firstEnd), clock)
			Expect(err).ToNot(HaveOccurred())
			second, err := period.NewWithClock(makeRecurring([]common.DayOfWeek{common.DayAll}, secondStart, secondEnd), clock)
			Expect(err).ToNot(HaveOccurred())

			Expect(first.IsActive).To(Equal(firstActive))
			Expect(second.IsActive).To(Equal(secondActive))
		},
		Entry("evening still active at 23:59:59.0", "21:00", "23:59", "00:00", "04:59",
			time.Date(2026, 3, 9, 23, 59, 59, 0, utc), true, false),
		Entry("evening still active at 23:59:59.5", "21:00", "23:59", "00:00", "04:59",
			time.Date(2026, 3, 9, 23, 59, 59, 500000000, utc), true, false),
		Entry("night starts at 00:00:00.0", "21:00", "23:59", "00:00", "04:59",
			time.Date(2026, 3, 10, 0, 0, 0, 0, utc), false, true),
		Entry("night active at 00:00:00.5", "21:00", "23:59", "00:00", "04:59",
			time.Date(2026, 3, 10, 0, 0, 0, 500000000, utc), false, true),
		Entry("morning still active at 12:00:59.9", "08:00", "12:00", "12:01", "18:00",
			time.Date(2026, 3, 9, 12, 0, 59, 900000000, utc), true, false),
		Entry("afternoon starts at 12:01:00", "08:00", "12:00", "12:01", "18:00",
			time.Date(2026, 3, 9, 12, 1, 0, 0, utc), false, true),
	)
})
