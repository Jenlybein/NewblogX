package clickhouse

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"

	"myblogx/internal/apperr"
	"myblogx/internal/platform/timezone"
	"myblogx/internal/testkit/proptest"
)

// TestAIBucketFormatParityProperty verifies BUG-129 across arbitrary timestamps
// in all 12 months, leap days, and CST boundary hours: ClickHouse formatDateTime
// string rendering matches Go's aiBucketGoFormat byte-for-byte (never emitting
// month names via %M instead of minutes via %i).
func TestAIBucketFormatParityProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		sec := rapid.Int64Range(
			time.Date(2020, 1, 1, 0, 0, 0, 0, cst).Unix(),
			time.Date(2035, 12, 31, 23, 59, 59, 0, cst).Unix(),
		).Draw(rt, "sec")
		at := time.Unix(sec, 0).In(cst)

		goKey := at.Format(aiBucketGoFormat)
		chKey := chFormatSample(t, aiBucketCHFormat, at)
		if chKey != goKey {
			rt.Fatalf("bucket format mismatch at %s: ch=%q go=%q", at.Format(time.RFC3339), chKey, goKey)
		}
		if len(chKey) != len("2006-01-02 15:04:05") {
			rt.Fatalf("unexpected bucket key length %d: %q", len(chKey), chKey)
		}
	})
}

type stubCHConnector struct {
	queryFn func(query string, args []driver.NamedValue) (driver.Rows, error)
}

func (c stubCHConnector) Connect(context.Context) (driver.Conn, error) { return stubCHConn(c), nil }
func (c stubCHConnector) Driver() driver.Driver                        { return nil }

type stubCHConn struct {
	queryFn func(query string, args []driver.NamedValue) (driver.Rows, error)
}

func (c stubCHConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("unsupported") }
func (c stubCHConn) Close() error                        { return nil }
func (c stubCHConn) Begin() (driver.Tx, error)           { return nil, errors.New("unsupported") }
func (c stubCHConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	return c.queryFn(query, args)
}

type stubCHRows struct {
	data   [][]driver.Value
	idx    int
	endErr error
}

func (r *stubCHRows) Columns() []string { return []string{"day", "c"} }
func (r *stubCHRows) Close() error      { return nil }
func (r *stubCHRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.data) {
		if r.endErr != nil {
			return r.endErr
		}
		return io.EOF
	}
	copy(dest, r.data[r.idx])
	r.idx++
	return nil
}

// TestCountDailyStudioActivityProperty verifies BUG-131 at the CountDailyStudioActivity
// boundary: valid string day rows scan accurately, since is bound as a UTC time.Time
// aligned to Asia/Shanghai midnight (never a string literal), query/scan/iter errors
// propagate instead of being swallowed, and non-positive days or zero userID short-circuit.
func TestCountDailyStudioActivityProperty(t *testing.T) {
	proptest.Check(t, func(rt *rapid.T) {
		userID := rapid.Uint64Range(0, 100000).Draw(rt, "userID")
		days := rapid.IntRange(-5, 180).Draw(rt, "days")
		mode := rapid.IntRange(0, 3).Draw(rt, "mode") // 0=ok, 1=queryErr, 2=badScanType, 3=iterErr

		rowCount := rapid.IntRange(0, 8).Draw(rt, "rowCount")
		want := make([]DailyActivityCount, rowCount)
		rawRows := make([][]driver.Value, rowCount)
		for i := 0; i < rowCount; i++ {
			day := fmt.Sprintf("2026-%02d-%02d", rapid.IntRange(1, 12).Draw(rt, "m"), rapid.IntRange(1, 28).Draw(rt, "d"))
			cnt := rapid.IntRange(1, 500).Draw(rt, "c")
			want[i] = DailyActivityCount{Day: day, Count: cnt}
			rawRows[i] = []driver.Value{day, int64(cnt)}
		}

		var gotQuery string
		var gotArgs []driver.NamedValue
		called := false
		db := sql.OpenDB(stubCHConnector{
			queryFn: func(query string, args []driver.NamedValue) (driver.Rows, error) {
				called = true
				gotQuery = query
				gotArgs = args
				switch mode {
				case 1:
					return nil, errors.New("clickhouse down")
				case 2:
					return &stubCHRows{data: [][]driver.Value{{"2026-11-11", "not-an-int"}}}, nil
				case 3:
					return &stubCHRows{data: rawRows, endErr: errors.New("stream reset")}, nil
				default:
					return &stubCHRows{data: rawRows}, nil
				}
			},
		})
		defer db.Close()

		got, err := CountDailyStudioActivity(Options{ClickHouse: db}, userID, days)
		if userID == 0 || days <= 0 {
			if err != nil || got != nil || called {
				rt.Fatalf("expected short-circuit for userID=%d days=%d, got=%v err=%v called=%v", userID, days, got, err, called)
			}
			return
		}
		if !called {
			rt.Fatal("expected query to execute")
		}
		if !strings.Contains(gotQuery, "toString(toDate(ts, ?))") {
			rt.Fatalf("SQL must wrap day in toString(toDate(...)): %s", gotQuery)
		}
		if len(gotArgs) != 3 || gotArgs[0].Value != timezone.Name {
			rt.Fatalf("unexpected query args: %#v", gotArgs)
		}
		sinceVal, ok := gotArgs[2].Value.(time.Time)
		if !ok || sinceVal.Location() != time.UTC {
			rt.Fatalf("since arg must be UTC time.Time, got %T (%#v)", gotArgs[2].Value, gotArgs[2].Value)
		}

		switch mode {
		case 1, 2, 3:
			if err == nil {
				rt.Fatalf("mode=%d error must propagate, not be swallowed", mode)
			}
		default:
			if err != nil {
				rt.Fatalf("unexpected error: %v", err)
			}
			if len(got) != len(want) {
				rt.Fatalf("row count mismatch: got=%d want=%d", len(got), len(want))
			}
			for i := range want {
				if got[i] != want[i] {
					rt.Fatalf("row[%d] got=%+v want=%+v", i, got[i], want[i])
				}
			}
		}
	})
}

// TestFuzzyTimeRangeAndRuntimeWhereProperty verifies BUG-132:
// fuzzy log queries accept both bounds empty (injecting default 7d ts >= ? filter)
// and explicit ranges iff 0 <= end-start <= 7d; half-open, inverted, or >7d spans
// return CodeCommonInvalidArgument; status_class only accepts 2xx..5xx.
func TestFuzzyTimeRangeAndRuntimeWhereProperty(t *testing.T) {
	base := time.Date(2026, 11, 1, 0, 0, 0, 0, cst)
	const maxSpan = 7 * 24 * time.Hour

	proptest.Check(t, func(rt *rapid.T) {
		hasFuzzy := rapid.Bool().Draw(rt, "hasFuzzy")
		fuzzy := ""
		if hasFuzzy {
			fuzzy = rapid.SampledFrom([]string{"timeout", "panic", "err-502"}).Draw(rt, "fuzzy")
		}
		rangeMode := rapid.IntRange(0, 3).Draw(rt, "rangeMode") // 0=bothEmpty, 1=startOnly, 2=endOnly, 3=both
		var tr LogTimeRange
		var span time.Duration
		switch rangeMode {
		case 1:
			tr.StartAt = base.Format(aiBucketGoFormat)
		case 2:
			tr.EndAt = base.Format(aiBucketGoFormat)
		case 3:
			deltaSec := rapid.Int64Range(-48*3600, 14*24*3600).Draw(rt, "deltaSec")
			span = time.Duration(deltaSec) * time.Second
			tr.StartAt = base.Format(aiBucketGoFormat)
			tr.EndAt = base.Add(span).Format(aiBucketGoFormat)
		}

		err := ensureFuzzyTimeRange(tr, fuzzy)
		if !hasFuzzy {
			if err != nil {
				rt.Fatalf("non-fuzzy query should allow range %+v, got %v", tr, err)
			}
		} else {
			wantOK := rangeMode == 0 || (rangeMode == 3 && span >= 0 && span <= maxSpan)
			if wantOK && err != nil {
				rt.Fatalf("expected valid fuzzy range (mode=%d span=%s), got %v", rangeMode, span, err)
			}
			if !wantOK && !apperr.IsCode(err, apperr.CodeCommonInvalidArgument) {
				rt.Fatalf("expected CodeCommonInvalidArgument (mode=%d span=%s), got %v", rangeMode, span, err)
			}
		}

		// When fuzzy is set and both bounds are empty, buildRuntimeWhere must auto-fill default 7d cutoff.
		if hasFuzzy && rangeMode == 0 {
			statusClass := rapid.SampledFrom([]string{"", "2xx", "3xx", "4xx", "5xx", "1xx", "6xx", "bad"}).Draw(rt, "statusClass")
			where, args, werr := buildRuntimeWhere(RuntimeLogQuery{
				Key:          fuzzy,
				StatusClass:  statusClass,
				MinLatencyMS: rapid.IntRange(0, 5000).Draw(rt, "lat"),
			})
			validClass := statusClass == "" || statusClass == "2xx" || statusClass == "3xx" || statusClass == "4xx" || statusClass == "5xx"
			if !validClass {
				if !apperr.IsCode(werr, apperr.CodeCommonInvalidArgument) {
					rt.Fatalf("invalid status_class %q should fail validation, got %v", statusClass, werr)
				}
				return
			}
			if werr != nil {
				rt.Fatalf("buildRuntimeWhere failed for valid class %q: %v", statusClass, werr)
			}
			if !strings.Contains(where, "AND ts >= ?") {
				rt.Fatalf("missing default 7d cutoff in WHERE: %s", where)
			}
			if len(args) == 0 {
				rt.Fatalf("expected bound args for WHERE %s", where)
			}
		}
	})
}
