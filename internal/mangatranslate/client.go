package mangatranslate

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

type Block struct {
	ID          int     `json:"id"`
	Xyxy        [4]int  `json:"xyxy"`
	BubbleXyxy  *[4]int `json:"bubble_xyxy"`
	TextClass   string  `json:"text_class"`
	Angle       float64 `json:"angle"`
	Direction   string  `json:"direction"`
	Text        string  `json:"text"`
	Translation string  `json:"translation"`
	FontColor   []int   `json:"font_color"`
}

type RenderOpts struct {
	ImgFmt       string
	FontSizeMax  int
	FontSizeMin  int
	FontFamily   string
	Color        string
	Outline      bool
	OutlineColor string
	UpperCase    bool
}

func (o RenderOpts) normalized() RenderOpts {
	out := o
	if out.ImgFmt == "" {
		out.ImgFmt = "webp"
	}
	if out.FontSizeMax <= 0 {
		out.FontSizeMax = 120
	}
	if out.FontSizeMin <= 0 {
		out.FontSizeMin = 10
	}
	if out.Color == "" {
		out.Color = "#000000"
	}
	if out.OutlineColor == "" {
		out.OutlineColor = "#FFFFFF"
	}
	return out
}

type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

// ipv4FirstDialer prefers IPv4 because many self-hosted boxes have no IPv6
// route while Cloudflare tunnel hostnames publish both A and AAAA records.
// The dialer falls back to the requested network so IPv6-only hosts keep
// working.
func ipv4FirstDialer(ctx context.Context, network, addr string) (net.Conn, error) {
	d := &net.Dialer{Timeout: 30 * time.Second}
	if strings.HasPrefix(network, "tcp") {
		if conn, err := d.DialContext(ctx, "tcp4", addr); err == nil {
			return conn, nil
		}
	}
	return d.DialContext(ctx, network, addr)
}

func NewClient(baseURL, token string) *Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = ipv4FirstDialer
	return &Client{
		BaseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		Token:   strings.TrimSpace(token),
		HTTP:    &http.Client{Timeout: 95 * time.Second, Transport: transport},
	}
}

func (c *Client) post(ctx context.Context, path string, payload any, out any) error {
	if strings.TrimSpace(c.BaseURL) == "" {
		return fmt.Errorf("manga processor server URL not configured")
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("manga processor %s: %w", path, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 200<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(raw))
		if len(msg) > 500 {
			msg = msg[:500]
		}
		var detail struct {
			Detail string `json:"detail"`
		}
		if jerr := json.Unmarshal(raw, &detail); jerr == nil && strings.TrimSpace(detail.Detail) != "" {
			msg = detail.Detail
			if len(msg) > 500 {
				msg = msg[:500]
			}
		}
		return fmt.Errorf("manga processor %s status %d: %s", path, resp.StatusCode, msg)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("manga processor %s decode: %w", path, err)
	}
	return nil
}

type processResponse struct {
	Blocks       []Block `json:"blocks"`
	CleanedImage string  `json:"cleaned_image"`
	ImgFmt       string  `json:"img_fmt"`
}

func (c *Client) Process(ctx context.Context, imgB64, sourceLang, ocrLang string, hdLimit int, imgFmt string) ([]Block, string, error) {
	if strings.TrimSpace(imgFmt) == "" {
		imgFmt = "webp"
	}
	if hdLimit < 0 {
		hdLimit = 1024
	}
	if strings.TrimSpace(sourceLang) == "" {
		sourceLang = "Japanese"
	}
	if strings.TrimSpace(ocrLang) == "" {
		ocrLang = "latin"
	}
	var out processResponse
	err := c.post(ctx, "/process", map[string]any{
		"image":       imgB64,
		"blocks":      []any{},
		"source_lang": sourceLang,
		"ocr_lang":    ocrLang,
		"hd_limit":    hdLimit,
		"img_fmt":     imgFmt,
	}, &out)
	if err != nil {
		return nil, "", err
	}
	return out.Blocks, out.CleanedImage, nil
}

type renderResponse struct {
	FinalImage string `json:"final_image"`
	ImgFmt     string `json:"img_fmt"`
}

func (c *Client) Render(ctx context.Context, cleanedB64 string, blocks []Block, opts RenderOpts) (string, error) {
	o := opts.normalized()
	if blocks == nil {
		blocks = []Block{}
	}
	var out renderResponse
	err := c.post(ctx, "/render", map[string]any{
		"image":         cleanedB64,
		"blocks":        blocks,
		"img_fmt":       o.ImgFmt,
		"font_size":     o.FontSizeMax,
		"min_font_size": o.FontSizeMin,
		"font_family":   o.FontFamily,
		"color":         o.Color,
		"outline":       o.Outline,
		"outline_color": o.OutlineColor,
		"upper_case":    o.UpperCase,
	}, &out)
	if err != nil {
		return "", err
	}
	return out.FinalImage, nil
}

type HealthResponse struct {
	OK        bool     `json:"ok"`
	Device    string   `json:"device"`
	Providers []string `json:"providers"`
}

func (c *Client) Health(ctx context.Context) (HealthResponse, error) {
	var out HealthResponse
	if strings.TrimSpace(c.BaseURL) == "" {
		return out, fmt.Errorf("manga processor server URL not configured")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/health", nil)
	if err != nil {
		return out, err
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return out, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return out, fmt.Errorf("manga processor health status %d", resp.StatusCode)
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return out, err
	}
	return out, nil
}

func (c *Client) Fonts(ctx context.Context) ([]string, error) {
	var out struct {
		Fonts []string `json:"fonts"`
	}
	if strings.TrimSpace(c.BaseURL) == "" {
		return nil, fmt.Errorf("manga processor server URL not configured")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/fonts", nil)
	if err != nil {
		return nil, err
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("manga processor fonts status %d", resp.StatusCode)
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out.Fonts, nil
}
