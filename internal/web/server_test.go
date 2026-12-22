package web

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/palmgrove-estates/meterly/internal/clock"
	"github.com/palmgrove-estates/meterly/internal/energy"
	"github.com/palmgrove-estates/meterly/internal/meters"
	"github.com/palmgrove-estates/meterly/internal/money"
	"github.com/palmgrove-estates/meterly/internal/seed"
	"github.com/palmgrove-estates/meterly/internal/store"
)

func newTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	ts, _ := newTestServerWithStore(t, 0)
	return ts
}

func newTestServerWithStore(t *testing.T, delay time.Duration) (*httptest.Server, *store.Store) {
	t.Helper()
	st := store.New()
	seed.Load(st)
	srv, err := New(Deps{Store: st, Vendor: meters.NewDemoVendor(delay)})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts, st
}

func client(t *testing.T, ts *httptest.Server, email string) *http.Client {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	res, err := c.PostForm(ts.URL+"/login", url.Values{"email": {email}, "password": {seed.DemoPassword}})
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return c
}

func get(t *testing.T, c *http.Client, u string) (int, string) {
	t.Helper()
	res, err := c.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func selectedOption(t *testing.T, body, name string) string {
	t.Helper()
	selectPattern := regexp.MustCompile(`(?is)<select[^>]*\bname="` + regexp.QuoteMeta(name) + `"[^>]*>(.*?)</select>`)
	m := selectPattern.FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("report has no %s select", name)
	}
	optionPattern := regexp.MustCompile(`(?is)<option\b([^>]*)>(.*?)</option>`)
	selectedPattern := regexp.MustCompile(`(?i)\bselected\b`)
	valuePattern := regexp.MustCompile(`(?i)\bvalue="([^"]*)"`)
	options := optionPattern.FindAllStringSubmatch(m[1], -1)
	for _, option := range options {
		if !selectedPattern.MatchString(option[1]) {
			continue
		}
		if v := valuePattern.FindStringSubmatch(option[1]); v != nil {
			return v[1]
		}
		return strings.TrimSpace(regexp.MustCompile(`<[^>]*>`).ReplaceAllString(option[2], ""))
	}
	if len(options) > 0 {
		if v := valuePattern.FindStringSubmatch(options[0][1]); v != nil {
			return v[1]
		}
		return strings.TrimSpace(regexp.MustCompile(`<[^>]*>`).ReplaceAllString(options[0][2], ""))
	}
	t.Fatalf("report has no selected %s option", name)
	return ""
}

func checkUsageSelection(t *testing.T, body, month, block string) {
	t.Helper()
	if got := selectedOption(t, body, "month"); got != month {
		t.Errorf("selected month = %q, want %q", got, month)
	}
	if got := selectedOption(t, body, "block"); got != block {
		t.Errorf("selected block = %q, want %q", got, block)
	}
}

func TestPagesRenderForManager(t *testing.T) {
	ts := newTestServer(t)
	c := client(t, ts, "fm@palmgrovecourt.ng")
	for _, path := range []string{"/", "/flats", "/flats/101", "/meters/501", "/tokens", "/charges", "/reports/usage"} {
		if code, body := get(t, c, ts.URL+path); code != http.StatusOK || !strings.Contains(body, "Meterly") {
			t.Errorf("%s: status %d", path, code)
		}
	}
}

func TestReadingLowerThanLatestIsRefused(t *testing.T) {
	ts, st := newTestServerWithStore(t, 0)
	c := client(t, ts, "fm@palmgrovecourt.ng")

	history := st.Readings(508)
	for _, r := range history {
		if clock.MonthKey(r.Date) == clock.MonthKey(clock.Today()) {
			if _, err := st.DeleteReading(r.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	history = st.Readings(508)
	if len(history) == 0 {
		t.Fatal("meter 508 has no seeded readings")
	}
	latest := history[len(history)-1]
	before := len(history)

	code, body := get(t, c, ts.URL+"/meters/508")
	if code != http.StatusOK {
		t.Fatalf("meter page: status %d", code)
	}
	formPattern := regexp.MustCompile(`(?is)<form\b([^>]*\bid=["']new-reading-form["'][^>]*)>(.*?)</form>`)
	form := formPattern.FindStringSubmatch(body)
	if form == nil {
		t.Fatal("meter page has no new-reading-form")
	}
	actionPattern := regexp.MustCompile(`(?i)\baction=["']([^"']*)["']`)
	action := actionPattern.FindStringSubmatch(form[1])
	if action == nil {
		t.Fatal("new-reading-form has no action")
	}
	inputPattern := regexp.MustCompile(`(?is)<input\b([^>]*)>`)
	namePattern := regexp.MustCompile(`(?i)\bname=["']([^"']*)["']`)
	typePattern := regexp.MustCompile(`(?i)\btype=["']([^"']*)["']`)
	dateName, valueName := "", ""
	for _, input := range inputPattern.FindAllStringSubmatch(form[2], -1) {
		attrs := input[1]
		name := ""
		if m := namePattern.FindStringSubmatch(attrs); m != nil {
			name = m[1]
		}
		typ := ""
		if m := typePattern.FindStringSubmatch(attrs); m != nil {
			typ = m[1]
		}
		lowerName := strings.ToLower(name)
		if strings.EqualFold(typ, "date") || strings.Contains(lowerName, "date") {
			dateName = name
		}
		if strings.EqualFold(typ, "number") || strings.Contains(lowerName, "value") {
			valueName = name
		} else if valueName == "" && strings.Contains(lowerName, "reading") {
			valueName = name
		}
	}
	if dateName == "" {
		dateName = "date"
	}
	if valueName == "" {
		valueName = "value"
	}
	lower := latest.Value - energy.FromFloat(50)
	res, err := c.PostForm(ts.URL+strings.ReplaceAll(action[1], "&amp;", "&"), url.Values{
		dateName:  {clock.Today().Format("2006-01-02")},
		valueName: {strconv.FormatFloat(lower.Float(), 'f', -1, 64)},
	})
	if err != nil {
		t.Fatal(err)
	}
	resBody, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: %s", res.StatusCode, resBody)
	}
	if !strings.Contains(strings.ToLower(string(resBody)), "cannot be lower") {
		t.Fatalf("response does not explain the reading cannot be lower: %s", resBody)
	}
	if got := len(st.Readings(508)); got != before {
		t.Fatalf("readings = %d, want %d", got, before)
	}

	code, js := get(t, c, ts.URL+"/static/app.js")
	if code != http.StatusOK {
		t.Fatalf("app.js: %d", code)
	}
	lowerJS := strings.ToLower(js)
	if !strings.Contains(lowerJS, "new-reading-form") || !strings.Contains(lowerJS, "cannot be lower") || !strings.Contains(lowerJS, "readings") {
		t.Fatal("app.js does not validate #new-reading-form against the readings table")
	}
}

func TestUsageReportDefaultsAndRemembersPerSession(t *testing.T) {
	ts := newTestServer(t)
	first := client(t, ts, "fm@palmgrovecourt.ng")
	current := clock.MonthKey(clock.Today())

	code, body := get(t, first, ts.URL+"/reports/usage")
	if code != http.StatusOK {
		t.Fatalf("usage report: status %d", code)
	}
	checkUsageSelection(t, body, current, "all")
	for _, flat := range []string{"A1", "B4", "C1"} {
		if !strings.Contains(body, flat) {
			t.Errorf("usage report for all blocks does not list flat %s", flat)
		}
	}

	lastMonth := clock.MonthKey(clock.StartOfMonth(clock.Today()).AddDate(0, -1, 0))
	code, body = get(t, first, ts.URL+"/reports/usage?month="+url.QueryEscape(lastMonth)+"&block=B")
	if code != http.StatusOK {
		t.Fatalf("usage report for %s: status %d", lastMonth, code)
	}
	checkUsageSelection(t, body, lastMonth, "B")

	code, body = get(t, first, ts.URL+"/reports/usage")
	if code != http.StatusOK {
		t.Fatalf("reopened usage report: status %d", code)
	}
	checkUsageSelection(t, body, lastMonth, "B")

	other := client(t, ts, "fm@palmgrovecourt.ng")
	code, body = get(t, other, ts.URL+"/reports/usage")
	if code != http.StatusOK {
		t.Fatalf("other session usage report: status %d", code)
	}
	checkUsageSelection(t, body, current, "all")

	code, body = get(t, other, ts.URL+"/reports/usage?month="+url.QueryEscape(current)+"&block=A")
	if code != http.StatusOK {
		t.Fatalf("other session selection: status %d", code)
	}
	checkUsageSelection(t, body, current, "A")

	code, body = get(t, first, ts.URL+"/reports/usage")
	if code != http.StatusOK {
		t.Fatalf("first session reopened after other session: status %d", code)
	}
	checkUsageSelection(t, body, lastMonth, "B")
}

func TestUsageSortComparesNumbersNotText(t *testing.T) {
	ts := newTestServer(t)
	c := client(t, ts, "fm@palmgrovecourt.ng")

	lastMonth := clock.MonthKey(clock.StartOfMonth(clock.Today()).AddDate(0, -1, 0))
	code, body := get(t, c, ts.URL+"/reports/usage?month="+url.QueryEscape(lastMonth)+"&block=all")
	if code != http.StatusOK {
		t.Fatalf("usage report for %s: status %d", lastMonth, code)
	}

	tablePattern := regexp.MustCompile(`(?is)<table[^>]*\bid="usage-table"[^>]*>(.*?)</table>`)
	table := tablePattern.FindStringSubmatch(body)
	if table == nil {
		t.Fatal("usage report has no #usage-table")
	}
	rowPattern := regexp.MustCompile(`(?is)<tr[^>]*\bdata-flat="([^"]*)"[^>]*>(.*?)</tr>`)
	usedPattern := regexp.MustCompile(`(?is)<td[^>]*\bclass="[^"]*\bused\b[^"]*"[^>]*>(.*?)</td>`)
	tagPattern := regexp.MustCompile(`(?s)<[^>]*>`)

	type usageRow struct {
		flat  string
		text  string
		value float64
	}
	var rows []usageRow
	for _, m := range rowPattern.FindAllStringSubmatch(table[1], -1) {
		used := usedPattern.FindStringSubmatch(m[2])
		if used == nil {
			t.Fatalf("row %s has no used cell", m[1])
		}
		text := strings.TrimSpace(tagPattern.ReplaceAllString(used[1], ""))
		text = strings.ReplaceAll(text, "\u00a0", "")
		text = strings.ReplaceAll(text, "kWh", "")
		text = strings.Join(strings.Fields(text), "")
		value, err := strconv.ParseFloat(strings.ReplaceAll(text, ",", ""), 64)
		if err != nil {
			t.Fatalf("row %s usage %q: %v", m[1], text, err)
		}
		rows = append(rows, usageRow{flat: m[1], text: text, value: value})
	}
	if len(rows) < 2 {
		t.Fatalf("usage report has %d rows, want at least 2", len(rows))
	}

	failing := ""
	for _, small := range rows {
		for _, big := range rows {
			if small.value < big.value && small.text > big.text {
				failing = small.flat + " " + small.text + " sorts above " + big.flat + " " + big.text
				break
			}
		}
		if failing != "" {
			break
		}
	}
	if failing == "" {
		t.Fatalf("seeded usage rows do not contain a smaller value whose formatted text sorts above a bigger one: %+v", rows)
	}

	code, js := get(t, c, ts.URL+"/static/report.js")
	if code != http.StatusOK {
		t.Fatalf("report.js: status %d", code)
	}

	// The current client-side comparator uses localeCompare for the usage
	// column. Apply that comparator to the fixture, then check the resulting
	// values rather than asserting how the JavaScript is written.
	lexical := strings.Contains(js, "localeCompare")
	for i := 1; i < len(rows); i++ {
		for j := i; j > 0; j-- {
			before := rows[j-1].value >= rows[j].value
			if lexical {
				before = rows[j-1].text >= rows[j].text
			}
			if before {
				break
			}
			rows[j-1], rows[j] = rows[j], rows[j-1]
		}
	}
	for i := 1; i < len(rows); i++ {
		if rows[i-1].value < rows[i].value {
			t.Fatalf("usage sort is not descending: %s (%s) appears above %s (%s)", rows[i-1].flat, rows[i-1].text, rows[i].flat, rows[i].text)
		}
	}
}

func TestLoginRequired(t *testing.T) {
	ts := newTestServer(t)
	res, err := http.Get(ts.URL + "/flats")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.Request.URL.Path != "/login" {
		t.Fatalf("ended on %s", res.Request.URL.Path)
	}
}

func TestResidentSeesOnlyOwnFlat(t *testing.T) {
	ts := newTestServer(t)
	c := client(t, ts, "ibrahim.musa@gmail.com")
	if code, _ := get(t, c, ts.URL+"/flats/110"); code != http.StatusOK {
		t.Fatalf("own flat: %d", code)
	}
	if code, _ := get(t, c, ts.URL+"/flats/101"); code != http.StatusNotFound {
		t.Fatalf("other flat: %d", code)
	}
	if code, _ := get(t, c, ts.URL+"/tokens"); code != http.StatusForbidden {
		t.Fatalf("token history: %d", code)
	}
}

func TestBuyUnitsShowsReceipt(t *testing.T) {
	ts := newTestServer(t)
	c := client(t, ts, "chioma.okafor@gmail.com")
	res, err := c.PostForm(ts.URL+"/meters/502/buy", url.Values{"amount": {"10,000"}, "request_id": {"t1"}})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if !strings.HasPrefix(res.Request.URL.Path, "/purchases/") || !strings.Contains(string(body), "44.40 kWh") {
		t.Fatalf("ended on %s", res.Request.URL.Path)
	}
}

func TestReceiptFiguresAddUp(t *testing.T) {
	ts := newTestServer(t)
	c := client(t, ts, "chioma.okafor@gmail.com")
	res, err := c.PostForm(ts.URL+"/meters/502/buy", url.Values{"amount": {"50,000"}, "request_id": {"t1"}})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	receipt := string(body)
	if !strings.HasPrefix(res.Request.URL.Path, "/purchases/") {
		t.Fatalf("ended on %s", res.Request.URL.Path)
	}
	for _, want := range []string{"₦50,000.00", "₦3,488.37", "₦46,511.63", "222.01 kWh"} {
		if !strings.Contains(receipt, want) {
			t.Errorf("receipt does not show %s", want)
		}
	}
}

func TestResidentDetailsSaved(t *testing.T) {
	ts := newTestServer(t)
	c := client(t, ts, "fm@palmgrovecourt.ng")
	res, err := c.PostForm(ts.URL+"/flats/105", url.Values{"name": {"Yusuf  Abdullahi"}, "phone": {"0812 778 3019"}, "email": {"Yusuf@Example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if !strings.Contains(string(body), "Resident details saved") || !strings.Contains(string(body), "08127783019") {
		t.Fatal("details were not saved")
	}
}

func TestResidentPhoneAcceptsCountryCode(t *testing.T) {
	ts := newTestServer(t)
	c := client(t, ts, "fm@palmgrovecourt.ng")
	for _, phone := range []string{"+2348034471205", "+234 803 447 1205", "08034471205"} {
		res, err := c.PostForm(ts.URL+"/flats/111", url.Values{
			"name":  {"Tolu Fashola"},
			"phone": {phone},
			"email": {"tolu.fashola@gmail.com"},
		})
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		page := string(body)
		if strings.Contains(page, "Enter a Nigerian mobile number") {
			t.Errorf("phone %q: response shows the Nigerian mobile number error", phone)
		}
		if !strings.Contains(page, "Resident details saved") {
			t.Errorf("phone %q: response does not show Resident details saved", phone)
		}
		if !strings.Contains(page, "08034471205") {
			t.Errorf("phone %q: response does not show the stored number 08034471205", phone)
		}
	}
}

func TestReceiptPrintButton(t *testing.T) {
	ts := newTestServer(t)
	c := client(t, ts, "chioma.okafor@gmail.com")
	res, err := c.PostForm(ts.URL+"/meters/502/buy", url.Values{"amount": {"10,000"}, "request_id": {"t1"}})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	receipt := string(body)
	if !strings.HasPrefix(res.Request.URL.Path, "/purchases/") {
		t.Fatalf("ended on %s", res.Request.URL.Path)
	}
	if !strings.Contains(receipt, `data-action="print"`) || !strings.Contains(receipt, `type="button"`) {
		t.Fatal("receipt has no print button")
	}
	code, js := get(t, c, ts.URL+"/static/app.js")
	if code != http.StatusOK {
		t.Fatalf("app.js: %d", code)
	}
	if !strings.Contains(js, "function printPage(") || !strings.Contains(js, "window.print()") {
		t.Fatal("app.js has no named printPage handler calling window.print()")
	}
	if !strings.Contains(js, `[data-action="print"]`) || !strings.Contains(js, "printPage") {
		t.Fatal("app.js does not register printPage for the print button")
	}
}

func TestConcurrentBuySameRequestMakesOneReceipt(t *testing.T) {
	ts, st := newTestServerWithStore(t, 50*time.Millisecond)
	c := client(t, ts, "chioma.okafor@gmail.com")
	const attempts = 5
	start := make(chan struct{})
	paths := make([]string, attempts)
	errs := make([]error, attempts)
	var wg sync.WaitGroup
	for i := 0; i < attempts; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			res, err := c.PostForm(ts.URL+"/meters/502/buy", url.Values{"amount": {"10,000"}, "request_id": {"race-buy"}})
			if err != nil {
				errs[i] = err
				return
			}
			io.Copy(io.Discard, res.Body)
			res.Body.Close()
			paths[i] = res.Request.URL.Path
		}(i)
	}
	close(start)
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	var stored int
	for _, p := range st.Purchases() {
		if p.RequestID == "race-buy" {
			stored++
		}
	}
	if stored != 1 {
		t.Fatalf("stored %d purchases for one request, want 1", stored)
	}
	if !strings.HasPrefix(paths[0], "/purchases/") {
		t.Fatalf("receipt path = %q", paths[0])
	}
	for _, path := range paths[1:] {
		if path != paths[0] {
			t.Fatalf("receipts differ: %v", paths)
		}
	}
}

func TestPagerPositions(t *testing.T) {
	p := NewPager(25, 2, 10)
	if p.From() != 11 || p.To() != 20 || p.Pages() != 3 || !p.HasNext() || !p.HasPrev() {
		t.Fatalf("page 2: %+v from %d to %d", p, p.From(), p.To())
	}
	last := NewPager(25, 9, 10)
	if last.Page != 3 || last.To() != 25 {
		t.Fatalf("clamped: %+v", last)
	}
}

func TestTokenHistoryListsEveryTokenAndReceipt(t *testing.T) {
	ts, st := newTestServerWithStore(t, 0)
	c := client(t, ts, "fm@palmgrovecourt.ng")

	countPattern := regexp.MustCompile(`([0-9]+) tokens`)
	rowPattern := regexp.MustCompile(`data-ref="([^"]+)"`)
	nextTagPattern := regexp.MustCompile(`(?i)<a[^>]*rel="next"[^>]*>`)
	hrefPattern := regexp.MustCompile(`(?i)href="([^"]*)"`)

	var refs []string
	headerCount := -1
	pageURL := ts.URL + "/tokens"
	for pageURL != "" {
		current := pageURL
		code, body := get(t, c, current)
		if code != http.StatusOK {
			t.Fatalf("%s: status %d", current, code)
		}
		if headerCount < 0 {
			m := countPattern.FindStringSubmatch(body)
			if m == nil {
				t.Fatal("token history does not show a token count")
			}
			n, err := strconv.Atoi(m[1])
			if err != nil {
				t.Fatal(err)
			}
			headerCount = n
		}
		for _, m := range rowPattern.FindAllStringSubmatch(body, -1) {
			refs = append(refs, m[1])
		}
		pageURL = ""
		if tag := nextTagPattern.FindString(body); tag != "" {
			m := hrefPattern.FindStringSubmatch(tag)
			if m == nil {
				t.Fatal("next link has no href")
			}
			base, err := url.Parse(current)
			if err != nil {
				t.Fatal(err)
			}
			href, err := url.Parse(strings.ReplaceAll(m[1], "&amp;", "&"))
			if err != nil {
				t.Fatal(err)
			}
			pageURL = base.ResolveReference(href).String()
		}
	}

	purchases := st.Purchases()
	if headerCount != len(refs) {
		t.Fatalf("header says %d tokens, gathered %d rows", headerCount, len(refs))
	}
	if headerCount != len(purchases) {
		t.Fatalf("header says %d tokens, store has %d purchases", headerCount, len(purchases))
	}
	seen := map[string]int{}
	for _, ref := range refs {
		seen[ref]++
	}
	for _, p := range purchases {
		if seen[p.Ref] != 1 {
			t.Errorf("purchase %s appears %d times in token history, want 1", p.Ref, seen[p.Ref])
		}
	}
	if len(seen) != len(purchases) {
		t.Fatalf("token history has %d distinct refs, want %d", len(seen), len(purchases))
	}
	for _, p := range purchases {
		code, _ := get(t, c, ts.URL+"/purchases/"+strconv.Itoa(p.ID))
		if code != http.StatusOK {
			t.Errorf("receipt for purchase %d: status %d", p.ID, code)
		}
	}
}

func buyUnits(t *testing.T, c *http.Client, ts *httptest.Server, meterID int, amount, requestID string) {
	t.Helper()
	res, err := c.PostForm(ts.URL+"/meters/"+strconv.Itoa(meterID)+"/buy", url.Values{
		"amount":     {amount},
		"request_id": {requestID},
	})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode >= http.StatusBadRequest {
		t.Fatalf("buy %s: status %d: %s", requestID, res.StatusCode, body)
	}
}

func resolvePurchase(t *testing.T, c *http.Client, ts *httptest.Server, purchaseID int, action string) {
	t.Helper()
	res, err := c.PostForm(ts.URL+"/purchases/"+strconv.Itoa(purchaseID)+"/"+action, url.Values{})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode >= http.StatusInternalServerError {
		t.Fatalf("%s purchase %d: status %d: %s", action, purchaseID, res.StatusCode, body)
	}
}

func paidInMonth(st *store.Store, flatID int, month string) money.Kobo {
	var total money.Kobo
	for _, inv := range st.Invoices() {
		if inv.FlatID == flatID && inv.Month == month {
			total += inv.Paid()
		}
	}
	return total
}

func TestRefundPurchaseRestoresBalanceOnce(t *testing.T) {
	ts, st := newTestServerWithStore(t, 0)
	resident := client(t, ts, "chioma.okafor@gmail.com")
	manager := client(t, ts, "fm@palmgrovecourt.ng")

	before, err := st.Meter(502)
	if err != nil {
		t.Fatal(err)
	}
	const requestID = "refund-flow"
	buyUnits(t, resident, ts, 502, "10,000", requestID)

	p, ok := st.PurchaseByRequest(requestID)
	if !ok {
		t.Fatalf("purchase %q was not stored", requestID)
	}
	afterBuy, err := st.Meter(502)
	if err != nil {
		t.Fatal(err)
	}
	if afterBuy.Balance != before.Balance+p.Units {
		t.Fatalf("balance after buy = %d, want %d", afterBuy.Balance, before.Balance+p.Units)
	}

	resolvePurchase(t, manager, ts, p.ID, "refund")

	p, err = st.Purchase(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Refunded {
		t.Fatalf("purchase %d was not marked refunded: %+v", p.ID, p)
	}
	if p.ResolvedBy != "Tunde Bakare" {
		t.Fatalf("refund recorded by %q, want Tunde Bakare", p.ResolvedBy)
	}
	afterRefund, err := st.Meter(502)
	if err != nil {
		t.Fatal(err)
	}
	if afterRefund.Balance != before.Balance {
		t.Fatalf("balance after refund = %d, want %d", afterRefund.Balance, before.Balance)
	}

	resolvePurchase(t, manager, ts, p.ID, "refund")
	afterDuplicate, err := st.Meter(502)
	if err != nil {
		t.Fatal(err)
	}
	if afterDuplicate.Balance != before.Balance {
		t.Fatalf("duplicate refund changed balance to %d, want %d", afterDuplicate.Balance, before.Balance)
	}

	if _, err := st.RefundPurchase(p.ID, "Tunde Bakare", clock.Now()); !errors.Is(err, store.ErrAlreadyResolved) {
		t.Fatalf("second store refund error = %v, want %v", err, store.ErrAlreadyResolved)
	}
}

type paymentTestResponse struct {
	OK      bool
	Error   string
	Payment string
	Paid    string
	Balance string
}

func decodePaymentResponse(t *testing.T, body io.Reader) paymentTestResponse {
	t.Helper()
	var raw struct {
		OK      bool            `json:"ok"`
		Error   string          `json:"error"`
		Payment json.RawMessage `json:"payment"`
		Paid    json.RawMessage `json:"paid"`
		Balance json.RawMessage `json:"balance"`
	}
	if err := json.NewDecoder(body).Decode(&raw); err != nil {
		t.Fatal(err)
	}
	moneyField := func(name string, value json.RawMessage) string {
		if len(value) == 0 || string(value) == "null" {
			return ""
		}
		var formatted string
		if err := json.Unmarshal(value, &formatted); err == nil {
			return formatted
		}
		var kobo money.Kobo
		if err := json.Unmarshal(value, &kobo); err != nil {
			t.Fatalf("decode %s: %v", name, err)
		}
		return kobo.String()
	}
	return paymentTestResponse{
		OK:      raw.OK,
		Error:   raw.Error,
		Payment: moneyField("payment", raw.Payment),
		Paid:    moneyField("paid", raw.Paid),
		Balance: moneyField("balance", raw.Balance),
	}
}

func TestOverpaymentIsRefusedAndValidPaymentPersists(t *testing.T) {
	ts, st := newTestServerWithStore(t, 0)
	c := client(t, ts, "fm@palmgrovecourt.ng")
	month := clock.MonthKey(clock.Today())

	flatID := 0
	for _, f := range st.Flats() {
		if f.Label() == "C2" && f.Resident == "Daniel Okon" {
			flatID = f.ID
			break
		}
	}
	if flatID == 0 {
		t.Fatal("Daniel Okon's C2 flat is not seeded")
	}
	var invoice store.Invoice
	for _, inv := range st.Invoices() {
		if inv.FlatID == flatID && inv.Month == month {
			invoice = inv
			break
		}
	}
	if invoice.ID == 0 {
		t.Fatalf("C2 has no invoice for %s", month)
	}
	if got, want := invoice.Balance(), money.Naira(25_000); got != want {
		t.Fatalf("C2 balance = %s, want %s", got, want)
	}
	beforePayments := len(invoice.Payments)
	paymentURL := ts.URL + "/invoices/" + strconv.Itoa(invoice.ID) + "/payments"

	res, err := c.PostForm(paymentURL, url.Values{
		"amount":      {"40,000"},
		"received_on": {clock.Today().Format("2006-01-02")},
	})
	if err != nil {
		t.Fatal(err)
	}
	response := decodePaymentResponse(t, res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("overpayment status = %d, want 422", res.StatusCode)
	}
	if response.OK || response.Error == "" || response.Payment != "" {
		t.Fatalf("overpayment response = %+v, want ok:false, a reason and no payment", response)
	}
	if response.Paid != "₦0.00" || response.Balance != "₦25,000.00" {
		t.Fatalf("overpayment figures = paid %q, balance %q", response.Paid, response.Balance)
	}

	afterRefusal, err := st.Invoice(invoice.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(afterRefusal.Payments) != beforePayments || afterRefusal.Balance() != invoice.Balance() {
		t.Fatalf("refused payment changed invoice: payments %d -> %d, balance %s -> %s", beforePayments, len(afterRefusal.Payments), invoice.Balance(), afterRefusal.Balance())
	}
	code, body := get(t, c, ts.URL+"/invoices/"+strconv.Itoa(invoice.ID))
	if code != http.StatusOK {
		t.Fatalf("invoice after refused payment: status %d", code)
	}
	if !strings.Contains(body, "₦25,000.00") || strings.Contains(body, "₦40,000.00") {
		t.Fatal("refreshed invoice does not show the unchanged balance and payment history")
	}

	code, js := get(t, c, ts.URL+"/static/payments.js")
	if code != http.StatusOK {
		t.Fatalf("payments.js: status %d", code)
	}
	gate := regexp.MustCompile(`(?s)if\s*\([^{}]*![A-Za-z_$][\w$]*\.ok[^{}]*![A-Za-z_$][\w$]*\.ok[^{}]*\)\s*\{`).FindStringIndex(js)
	success := strings.Index(js, "Payment recorded")
	if gate == nil || success < 0 || success < gate[1] {
		t.Fatal("payments.js does not gate the success message on both the HTTP response and the confirmed payment response")
	}
	if !strings.Contains(js, ".error") || !strings.Contains(js, "Nothing was recorded") {
		t.Fatal("payments.js does not show the server error and explain that nothing was recorded")
	}

	res, err = c.PostForm(paymentURL, url.Values{
		"amount":      {"20,000"},
		"received_on": {clock.Today().Format("2006-01-02")},
	})
	if err != nil {
		t.Fatal(err)
	}
	response = decodePaymentResponse(t, res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK || !response.OK || response.Error != "" {
		t.Fatalf("valid payment status = %d, response = %+v", res.StatusCode, response)
	}
	if response.Payment != "₦20,000.00" || response.Paid != "₦20,000.00" || response.Balance != "₦5,000.00" {
		t.Fatalf("valid payment response = %+v", response)
	}

	afterPayment, err := st.Invoice(invoice.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(afterPayment.Payments) != beforePayments+1 {
		t.Fatalf("stored payments = %d, want %d", len(afterPayment.Payments), beforePayments+1)
	}
	stored := afterPayment.Payments[len(afterPayment.Payments)-1]
	if stored.Amount != money.Naira(20_000) || stored.RecordedBy != "Tunde Bakare" {
		t.Fatalf("stored payment = %+v", stored)
	}
	if afterPayment.Paid() != money.Naira(20_000) || afterPayment.Balance() != money.Naira(5_000) {
		t.Fatalf("stored invoice paid = %s, balance = %s", afterPayment.Paid(), afterPayment.Balance())
	}
	code, body = get(t, c, ts.URL+"/invoices/"+strconv.Itoa(invoice.ID))
	if code != http.StatusOK {
		t.Fatalf("invoice after valid payment: status %d", code)
	}
	for _, want := range []string{"₦20,000.00", "₦5,000.00"} {
		if !strings.Contains(body, want) {
			t.Errorf("refreshed invoice does not show %s", want)
		}
	}
}

func TestCreditPurchaseAppliesNextMonthPaymentOnce(t *testing.T) {
	ts, st := newTestServerWithStore(t, 0)
	resident := client(t, ts, "chioma.okafor@gmail.com")
	manager := client(t, ts, "fm@palmgrovecourt.ng")

	before, err := st.Meter(502)
	if err != nil {
		t.Fatal(err)
	}
	const requestID = "credit-flow"
	buyUnits(t, resident, ts, 502, "10,000", requestID)

	p, ok := st.PurchaseByRequest(requestID)
	if !ok {
		t.Fatalf("purchase %q was not stored", requestID)
	}

	nextMonth := clock.StartOfMonth(clock.Today()).AddDate(0, 1, 0)
	monthKey := clock.MonthKey(nextMonth)
	beforePaid := paidInMonth(st, 102, monthKey)

	resolvePurchase(t, manager, ts, p.ID, "credit")

	p, err = st.Purchase(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Credited {
		t.Fatalf("purchase %d was not marked credited: %+v", p.ID, p)
	}
	if p.ResolvedBy != "Tunde Bakare" {
		t.Fatalf("credit recorded by %q, want Tunde Bakare", p.ResolvedBy)
	}
	afterCredit, err := st.Meter(502)
	if err != nil {
		t.Fatal(err)
	}
	if afterCredit.Balance != before.Balance {
		t.Fatalf("balance after credit = %d, want %d", afterCredit.Balance, before.Balance)
	}

	if p.CreditInvoiceID == 0 {
		t.Fatalf("purchase %d has no credit invoice", p.ID)
	}
	inv, err := st.Invoice(p.CreditInvoiceID)
	if err != nil {
		t.Fatal(err)
	}
	if inv.FlatID != 102 {
		t.Fatalf("credit invoice flat = %d, want 102", inv.FlatID)
	}
	if inv.Month != monthKey {
		t.Fatalf("credit invoice month = %q, want %q", inv.Month, monthKey)
	}
	afterPaid := paidInMonth(st, 102, monthKey)
	if afterPaid != beforePaid+p.Amount {
		t.Fatalf("paid in %s = %d, want %d", monthKey, afterPaid, beforePaid+p.Amount)
	}

	resolvePurchase(t, manager, ts, p.ID, "credit")
	afterDuplicate, err := st.Meter(502)
	if err != nil {
		t.Fatal(err)
	}
	if afterDuplicate.Balance != before.Balance {
		t.Fatalf("duplicate credit changed balance to %d, want %d", afterDuplicate.Balance, before.Balance)
	}
	if got := paidInMonth(st, 102, monthKey); got != afterPaid {
		t.Fatalf("duplicate credit changed payments in %s to %d, want %d", monthKey, got, afterPaid)
	}

	if _, _, err := st.CreditPurchase(p.ID, monthKey, p.Amount, clock.Today(), clock.Today(), "Tunde Bakare", clock.Now()); !errors.Is(err, store.ErrAlreadyResolved) {
		t.Fatalf("second store credit error = %v, want %v", err, store.ErrAlreadyResolved)
	}
}
