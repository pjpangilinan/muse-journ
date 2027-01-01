package spotify

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const baseURL = "https://api.spotify.com/v1"

type Client struct {
	http        *http.Client
	accessToken string
}

func NewClient(accessToken string) *Client {
	return &Client{
		http: &http.Client{
			Timeout:   30 * time.Second,
			Transport: &http.Transport{IdleConnTimeout: 15 * time.Second},
		},
		accessToken: accessToken,
	}
}

func (c *Client) SetToken(token string) {
	c.accessToken = token
}

func (c *Client) GetRecentlyPlayed(after string) (*RecentlyPlayedResponse, error) {
	u := fmt.Sprintf("%s/me/player/recently-played?limit=50", baseURL)
	if after != "" {
		u += "&after=" + url.QueryEscape(after)
	}

	var result RecentlyPlayedResponse
	if err := c.getJSON(u, "decode recently played", &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// GetArtists fetches full artist objects (including genres, followers, and popularity)
// in batches of up to 50 IDs via Spotify's GET /artists endpoint.
func (c *Client) GetArtists(ids []string) ([]Artist, error) {
	seen := make(map[string]struct{}, len(ids))
	unique := make([]string, 0, len(ids))
	for _, id := range ids {
		if id == "" {
			continue
		}
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			unique = append(unique, id)
		}
	}
	if len(unique) == 0 {
		return nil, nil
	}

	var all []Artist
	for start := 0; start < len(unique); start += 50 {
		end := start + 50
		if end > len(unique) {
			end = len(unique)
		}
		u := fmt.Sprintf("%s/artists?ids=%s", baseURL, url.QueryEscape(strings.Join(unique[start:end], ",")))
		var resp ArtistsResponse
		if err := c.getJSON(u, "decode artists", &resp); err != nil {
			return nil, err
		}
		all = append(all, resp.Artists...)
	}
	return all, nil
}

func (c *Client) getJSON(targetURL, decodeLabel string, dst any) error {
	var lastErr error
	for i := 0; i < 3; i++ {
		resp, err := c.get(targetURL)
		if err != nil {
			return err
		}

		if resp.StatusCode == http.StatusTooManyRequests {
			retry := resp.Header.Get("Retry-After")
			resp.Body.Close()
			wait, parseErr := strconv.Atoi(retry)
			if parseErr != nil || wait <= 0 {
				wait = 5
			}
			lastErr = fmt.Errorf("%w: retry after %d sec", ErrRateLimited, wait)
			time.Sleep(time.Duration(wait) * time.Second)
			continue
		}

		if resp.StatusCode == http.StatusUnauthorized {
			resp.Body.Close()
			return ErrUnauthorized
		}
		if resp.StatusCode != http.StatusOK {
			err := c.parseError(resp)
			resp.Body.Close()
			return err
		}

		if err := decodeJSON(resp.Body, dst); err != nil {
			resp.Body.Close()
			return fmt.Errorf("%s: %w", decodeLabel, err)
		}
		resp.Body.Close()
		return nil
	}
	return lastErr
}

func (c *Client) get(url string) (*http.Response, error) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	if c.accessToken == "" {
		return nil, ErrEmptyToken
	}
	req.Header.Set("Authorization", "Bearer "+c.accessToken)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("http do: %w", err)
	}
	return resp, nil
}

func (c *Client) parseError(resp *http.Response) error {
	body, _ := io.ReadAll(resp.Body)
	var errResp ErrorResponse
	if json.Unmarshal(body, &errResp) == nil && errResp.Error.Message != "" {
		return fmt.Errorf("spotify API error (HTTP %d): %s", resp.StatusCode, errResp.Error.Message)
	}
	msg := strings.TrimSpace(string(body))
	if msg == "" {
		msg = "no response body"
	}
	return fmt.Errorf("spotify API error (HTTP %d): %s", resp.StatusCode, msg)
}

func decodeJSON(r io.Reader, v any) error {
	return json.NewDecoder(r).Decode(v)
}
