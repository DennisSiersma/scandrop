package main

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Client talks eSCL (AirScan) plus the walkup extension that the HP
// LaserJet Pro 4302 uses for "scan to computer".
type Client struct {
	base string
	hc   *http.Client
}

// HTTPError carries the status code so callers can react to 404/503 etc.
type HTTPError struct {
	Status     int
	Op         string
	RetryAfter time.Duration
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("%s: printer antwoordde HTTP %d", e.Op, e.Status)
}

func statusOf(err error) int {
	var he *HTTPError
	if errors.As(err, &he) {
		return he.Status
	}
	return 0
}

func NewClient(host string) *Client {
	transport := &http.Transport{
		Proxy: nil, // printer staat op het lokale netwerk: nooit via een proxy
		DialContext: (&net.Dialer{
			Timeout:   6 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     60 * time.Second,
	}
	return &Client{base: "http://" + host, hc: &http.Client{Transport: transport}}
}

// pathOf turns an absolute Location ("http://HPxxxx.local./eSCL/...") into a
// path, so we keep talking to the address we already know works.
func pathOf(loc string) string {
	if u, err := url.Parse(loc); err == nil && u.Scheme != "" {
		p := u.EscapedPath()
		if u.RawQuery != "" {
			p += "?" + u.RawQuery
		}
		return p
	}
	if !strings.HasPrefix(loc, "/") {
		return "/" + loc
	}
	return loc
}

func retryAfter(h http.Header) time.Duration {
	v := strings.TrimSpace(h.Get("Retry-After"))
	if v == "" {
		return 0
	}
	if s, err := strconv.Atoi(v); err == nil && s >= 0 {
		d := time.Duration(s) * time.Second
		if d > time.Minute {
			d = time.Minute
		}
		return d
	}
	return 0
}

func (c *Client) do(ctx context.Context, method, path string, body []byte, timeout time.Duration) (*http.Response, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+pathOf(path), rdr)
	if err != nil {
		return nil, nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "text/xml")
	}
	req.Header.Set("Cache-Control", "no-cache")
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 256<<20))
	if err != nil {
		return resp, nil, err
	}
	return resp, data, nil
}

// ---------- capabilities and status ----------

type Capabilities struct {
	Model        string
	UUID         string
	Walkup       bool
	MaxShortcuts int
	AdfDuplex    bool
	// SubscriptionTimeout is how long the printer keeps a registration
	// (an hour on the 4302); zero when it does not say.
	SubscriptionTimeout time.Duration
}

type capsXML struct {
	MakeAndModel string `xml:"MakeAndModel"`
	UUID         string `xml:"UUID"`
	Walkup       *struct {
		MaxScanShortcuts    int `xml:"MaxScanShortcuts"`
		SubscriptionTimeout int `xml:"SubscriptionTimeout"`
	} `xml:"WalkupScanSupport"`
	Adf *struct {
		Duplex *struct{} `xml:"AdfDuplexInputCaps"`
	} `xml:"Adf"`
}

func (c *Client) Capabilities(ctx context.Context) (*Capabilities, error) {
	resp, data, err := c.do(ctx, http.MethodGet, "/eSCL/ScannerCapabilities", nil, 10*time.Second)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &HTTPError{Status: resp.StatusCode, Op: "scannermogelijkheden opvragen"}
	}
	var x capsXML
	if err := xml.Unmarshal(data, &x); err != nil {
		return nil, fmt.Errorf("scannermogelijkheden onleesbaar: %w", err)
	}
	caps := &Capabilities{Model: strings.TrimSpace(x.MakeAndModel), UUID: strings.TrimSpace(x.UUID)}
	if x.Walkup != nil {
		caps.Walkup = true
		caps.MaxShortcuts = x.Walkup.MaxScanShortcuts
		caps.SubscriptionTimeout = time.Duration(x.Walkup.SubscriptionTimeout) * time.Second
	}
	caps.AdfDuplex = x.Adf != nil && x.Adf.Duplex != nil
	return caps, nil
}

type ScannerStatus struct {
	State    string
	AdfState string
	Jobs     map[string]string // job-pad -> JobState
}

type statusXML struct {
	State    string `xml:"State"`
	AdfState string `xml:"AdfState"`
	Jobs     []struct {
		JobURI   string `xml:"JobUri"`
		JobState string `xml:"JobState"`
	} `xml:"Jobs>JobInfo"`
}

func (c *Client) Status(ctx context.Context) (*ScannerStatus, error) {
	resp, data, err := c.do(ctx, http.MethodGet, "/eSCL/ScannerStatus", nil, 10*time.Second)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &HTTPError{Status: resp.StatusCode, Op: "scannerstatus opvragen"}
	}
	var x statusXML
	if err := xml.Unmarshal(data, &x); err != nil {
		return nil, fmt.Errorf("scannerstatus onleesbaar: %w", err)
	}
	st := &ScannerStatus{State: x.State, AdfState: x.AdfState, Jobs: map[string]string{}}
	for _, j := range x.Jobs {
		st.Jobs[pathOf(j.JobURI)] = j.JobState
	}
	return st, nil
}

func (s *ScannerStatus) AdfLoaded() bool {
	return strings.EqualFold(s.AdfState, "ScannerAdfLoaded")
}

// ---------- walkup (scan to computer) ----------

const esclNS = "http://schemas.hp.com/imaging/escl/2011/05/03"

func xmlEscape(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func subscriptionXML(host string, shortcuts []string) []byte {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<WalkupScanSubscription xmlns="` + esclNS + `" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:schemaLocation="` + esclNS + ` eSCL.xsd">` + "\n")
	b.WriteString("\t<HostIdentifier>" + xmlEscape(host) + "</HostIdentifier>\n")
	b.WriteString("\t<Connection>Network</Connection>\n")
	b.WriteString("\t<Shortcuts>\n")
	for _, s := range shortcuts {
		b.WriteString("\t\t<Shortcut>" + xmlEscape(s) + "</Shortcut>\n")
	}
	b.WriteString("\t</Shortcuts>\n")
	b.WriteString("</WalkupScanSubscription>\n")
	return []byte(b.String())
}

// Subscribe makes this computer appear on the printer panel. It returns the
// subscription path, e.g. /eSCL/WalkupSubscriptions/<uuid>.
func (c *Client) Subscribe(ctx context.Context, host string, shortcuts []string) (string, error) {
	resp, _, err := c.do(ctx, http.MethodPost, "/eSCL/WalkupSubscriptions", subscriptionXML(host, shortcuts), 15*time.Second)
	if err != nil {
		return "", err
	}
	loc := resp.Header.Get("Location")
	if (resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK) || loc == "" {
		return "", &HTTPError{Status: resp.StatusCode, Op: "aanmelden bij de printer", RetryAfter: retryAfter(resp.Header)}
	}
	return pathOf(loc), nil
}

func (c *Client) Unsubscribe(ctx context.Context, sub string) error {
	resp, _, err := c.do(ctx, http.MethodDelete, sub, nil, 6*time.Second)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusNotFound {
		return &HTTPError{Status: resp.StatusCode, Op: "afmelden bij de printer"}
	}
	return nil
}

// WalkupSupported does a harmless GET on the subscription collection.
func (c *Client) WalkupSupported(ctx context.Context) (bool, error) {
	resp, _, err := c.do(ctx, http.MethodGet, "/eSCL/WalkupSubscriptions", nil, 8*time.Second)
	if err != nil {
		return false, err
	}
	return resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusMethodNotAllowed, nil
}

type WalkupEvent struct {
	Event       string
	Shortcut    string
	Duplex      string
	InputSource string
	ColorMode   string
	Resolution  int
	Raw         string
}

type walkupEventXML struct {
	Event    string `xml:"Event"`
	Shortcut string `xml:"Shortcut"`
	Settings struct {
		Duplex      string `xml:"Duplex"`
		InputSource string `xml:"InputSource"`
		ColorMode   string `xml:"ColorMode"`
		XResolution int    `xml:"XResolution"`
	} `xml:"ScanSettings"`
}

func parseWalkupEvent(data []byte) (*WalkupEvent, error) {
	var x walkupEventXML
	if err := xml.Unmarshal(data, &x); err != nil {
		return nil, fmt.Errorf("gebeurtenis van de printer onleesbaar: %w", err)
	}
	return &WalkupEvent{
		Event:       strings.TrimSpace(x.Event),
		Shortcut:    strings.TrimSpace(x.Shortcut),
		Duplex:      strings.TrimSpace(x.Settings.Duplex),
		InputSource: strings.TrimSpace(x.Settings.InputSource),
		ColorMode:   strings.TrimSpace(x.Settings.ColorMode),
		Resolution:  x.Settings.XResolution,
		Raw:         compactXML(data),
	}, nil
}

func compactXML(data []byte) string {
	s := string(data)
	if i := strings.Index(s, "?>"); i >= 0 && strings.HasPrefix(strings.TrimSpace(s), "<?xml") {
		s = s[i+2:]
	}
	var b strings.Builder
	for _, line := range strings.Split(s, "\n") {
		b.WriteString(strings.TrimSpace(line))
	}
	return b.String()
}

// NextEvent long-polls the subscription. It returns (nil, nil) when the poll
// times out without anything happening (HTTP 204).
func (c *Client) NextEvent(ctx context.Context, sub string, timeoutSec int) (*WalkupEvent, error) {
	if timeoutSec < 1 {
		timeoutSec = 1
	}
	path := fmt.Sprintf("%s/Event?timeout=%d", sub, timeoutSec)
	resp, data, err := c.do(ctx, http.MethodGet, path, nil, time.Duration(timeoutSec+15)*time.Second)
	if err != nil {
		return nil, err
	}
	switch resp.StatusCode {
	case http.StatusNoContent:
		return nil, nil
	case http.StatusOK:
		return parseWalkupEvent(data)
	default:
		return nil, &HTTPError{Status: resp.StatusCode, Op: "wachten op de printer", RetryAfter: retryAfter(resp.Header)}
	}
}

// ---------- scan jobs ----------

type JobSettings struct {
	InputSource string // "Feeder" of "Platen"
	Duplex      bool
	ColorMode   string // "RGB24" of "Grayscale8"
	Resolution  int
	Width       int // 1/300 inch
	Height      int // 1/300 inch
	ContextID   string
}

func paperSize(paper string, source string) (int, int) {
	if paper == "Letter" {
		return 2550, 3300
	}
	return 2480, 3508 // A4 in 1/300 inch
}

func (s JobSettings) XML() []byte {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<scan:ScanSettings xmlns:scan="` + esclNS + `" xmlns:pwg="http://www.pwg.org/schemas/2010/12/sm">` + "\n")
	b.WriteString("\t<pwg:Version>2.9</pwg:Version>\n")
	if s.ContextID != "" {
		b.WriteString("\t<scan:ContextID>" + xmlEscape(s.ContextID) + "</scan:ContextID>\n")
	}
	b.WriteString("\t<scan:Intent>Document</scan:Intent>\n")
	b.WriteString("\t<pwg:ScanRegions pwg:MustHonor=\"false\">\n")
	b.WriteString("\t\t<pwg:ScanRegion>\n")
	fmt.Fprintf(&b, "\t\t\t<pwg:Height>%d</pwg:Height>\n", s.Height)
	b.WriteString("\t\t\t<pwg:ContentRegionUnits>escl:ThreeHundredthsOfInches</pwg:ContentRegionUnits>\n")
	fmt.Fprintf(&b, "\t\t\t<pwg:Width>%d</pwg:Width>\n", s.Width)
	b.WriteString("\t\t\t<pwg:XOffset>0</pwg:XOffset>\n")
	b.WriteString("\t\t\t<pwg:YOffset>0</pwg:YOffset>\n")
	b.WriteString("\t\t</pwg:ScanRegion>\n")
	b.WriteString("\t</pwg:ScanRegions>\n")
	b.WriteString("\t<pwg:DocumentFormat>image/jpeg</pwg:DocumentFormat>\n")
	b.WriteString("\t<scan:DocumentFormatExt>image/jpeg</scan:DocumentFormatExt>\n")
	b.WriteString("\t<pwg:InputSource>" + s.InputSource + "</pwg:InputSource>\n")
	fmt.Fprintf(&b, "\t<scan:XResolution>%d</scan:XResolution>\n", s.Resolution)
	fmt.Fprintf(&b, "\t<scan:YResolution>%d</scan:YResolution>\n", s.Resolution)
	b.WriteString("\t<scan:ColorMode>" + s.ColorMode + "</scan:ColorMode>\n")
	if s.InputSource == "Feeder" {
		fmt.Fprintf(&b, "\t<scan:Duplex>%t</scan:Duplex>\n", s.Duplex)
	}
	b.WriteString("\t<scan:Brightness>4</scan:Brightness>\n")
	b.WriteString("\t<scan:Contrast>4</scan:Contrast>\n")
	b.WriteString("\t<scan:CompressionFactor>50</scan:CompressionFactor>\n")
	b.WriteString("</scan:ScanSettings>\n")
	return []byte(b.String())
}

// CreateJob starts a scan and returns the job path. A busy scanner (503/409)
// is retried for up to 30 seconds.
func (c *Client) CreateJob(ctx context.Context, s JobSettings) (string, error) {
	deadline := time.Now().Add(30 * time.Second)
	for {
		resp, _, err := c.do(ctx, http.MethodPost, "/eSCL/ScanJobs", s.XML(), 20*time.Second)
		if err != nil {
			return "", err
		}
		loc := resp.Header.Get("Location")
		if resp.StatusCode == http.StatusCreated && loc != "" {
			return pathOf(loc), nil
		}
		busy := resp.StatusCode == http.StatusServiceUnavailable || resp.StatusCode == http.StatusConflict
		if !busy || time.Now().After(deadline) {
			return "", &HTTPError{Status: resp.StatusCode, Op: "scanopdracht starten"}
		}
		if err := sleepCtx(ctx, time.Second); err != nil {
			return "", err
		}
	}
}

// NextDocument fetches the next page of a job. It returns (nil, nil) when
// the job has no more pages (HTTP 404, the normal end of an eSCL job).
func (c *Client) NextDocument(ctx context.Context, job string) ([]byte, error) {
	deadline := time.Now().Add(3 * time.Minute)
	for {
		resp, data, err := c.do(ctx, http.MethodGet, job+"/NextDocument", nil, 3*time.Minute)
		if err != nil {
			return nil, err
		}
		switch {
		case resp.StatusCode == http.StatusOK:
			return data, nil
		case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
			return nil, nil
		case resp.StatusCode == http.StatusServiceUnavailable && time.Now().Before(deadline):
			wait := retryAfter(resp.Header)
			if wait == 0 {
				wait = time.Second
			}
			if err := sleepCtx(ctx, wait); err != nil {
				return nil, err
			}
		default:
			return nil, &HTTPError{Status: resp.StatusCode, Op: "pagina ophalen"}
		}
	}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
