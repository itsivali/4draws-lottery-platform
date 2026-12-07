package api

import (
	"bytes"
	_ "embed"
	"fmt"
	"html/template"
	"net/http"
	"os"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"

	spec "github.com/itsivali/4draws-lottery-platform/api"
	"github.com/itsivali/4draws-lottery-platform/internal/compliance"
	"github.com/itsivali/4draws-lottery-platform/internal/platform/httpx"
)

// The home page (GET /) says what this API is to whoever opens api.4draws.co.ke: what 4draws is, how play and
// fairness work, the API's sections with links to the contract, and whether money is moving right now. Browsers get
// a page; a client that asks for JSON gets the same facts as JSON. It reads only public information.

const (
	siteURL     = "https://4draws.co.ke"
	sourceURL   = "https://github.com/itsivali/4draws-lottery-platform"
	verifierURL = "https://github.com/itsivali/4draws-fairness"
)

type apiSection struct {
	Name        string `json:"name" yaml:"name"`
	Description string `json:"description" yaml:"description"`
}

type apiDoc struct {
	Info struct {
		Title       string `yaml:"title"`
		Version     string `yaml:"version"`
		Description string `yaml:"description"`
	} `yaml:"info"`
	Tags  []apiSection              `yaml:"tags"`
	Paths map[string]map[string]any `yaml:"paths"`
}

// contract is the embedded OpenAPI document, read once.
var contract = func() apiDoc {
	var d apiDoc
	_ = yaml.Unmarshal(spec.OpenAPI, &d) // the openapi test fails on a document that does not parse
	return d
}()

type homeStatus struct {
	OperatingMode string   `json:"operating_mode"`
	RealMoney     bool     `json:"real_money"`
	MoneyMoves    bool     `json:"money_moves"`
	Paused        []string `json:"paused"`
}

type homeInfo struct {
	Name       string       `json:"name"`
	About      string       `json:"about"`
	Website    string       `json:"website"`
	Contract   string       `json:"contract"`
	BaseURL    string       `json:"base_url"`
	Version    string       `json:"version,omitempty"`
	Status     *homeStatus  `json:"status,omitempty"`
	Sections   []apiSection `json:"sections"`
	Operations int          `json:"operations"`
	Fairness   string       `json:"fairness_verifier"`
	Source     string       `json:"source"`
}

func (h *handlers) homeInfo(r *http.Request) homeInfo {
	info := homeInfo{
		Name:     "4draws API",
		About:    "The API behind 4draws, Kenya's M-Pesa raffle lottery: numbered tickets, four progressive jackpots, verifiable draws, prizes paid back to M-Pesa.",
		Website:  siteURL,
		Contract: "/openapi.yaml",
		BaseURL:  "/v1",
		Version:  shortVersion(os.Getenv("RENDER_GIT_COMMIT")),
		Sections: contract.Tags,
		Fairness: verifierURL,
		Source:   sourceURL,
	}
	for _, ops := range contract.Paths {
		for m := range ops {
			switch m {
			case "get", "post", "put", "patch", "delete":
				info.Operations++
			}
		}
	}
	if h.Gate != nil {
		if st, err := h.Gate.Current(r.Context()); err == nil {
			hs := &homeStatus{OperatingMode: string(st.Mode), RealMoney: st.RealMoney, MoneyMoves: st.Mode != compliance.Disabled, Paused: []string{}}
			if sw, err := h.Gate.Switches(r.Context()); err == nil {
				for _, s := range sw {
					if s.Paused {
						hs.Paused = append(hs.Paused, string(s.Area))
					}
				}
			}
			info.Status = hs
		}
	}
	return info
}

func shortVersion(commit string) string {
	if len(commit) > 7 {
		return commit[:7]
	}
	return commit
}

// wantsJSON is true when the client prefers JSON to HTML (an API client, curl -H 'Accept: application/json').
func wantsJSON(r *http.Request) bool {
	a := r.Header.Get("Accept")
	return strings.Contains(a, "application/json") && !strings.Contains(a, "text/html")
}

// homeOp is one operation of the contract, for the page's explorer.
type homeOp struct {
	Method, Path, Summary, Access string
}

// homeGroup is one section of the contract with its operations.
type homeGroup struct {
	apiSection
	Ops []homeOp
}

// groups lists the contract's operations by section, in the contract's order of sections, then by path and method.
var groups = func() []homeGroup {
	order := map[string]int{}
	out := make([]homeGroup, len(contract.Tags))
	for i, t := range contract.Tags {
		order[t.Name] = i
		out[i] = homeGroup{apiSection: t}
	}
	paths := make([]string, 0, len(contract.Paths))
	for p := range contract.Paths {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		for _, m := range []string{"get", "post", "put", "patch", "delete"} {
			op, ok := contract.Paths[p][m].(map[string]any)
			if !ok {
				continue
			}
			access := "Player"
			if sec, ok := op["security"].([]any); ok {
				switch {
				case len(sec) == 0:
					access = "Public"
				case strings.Contains(fmt.Sprint(sec), "staffBearer"):
					access = "Staff"
				}
			}
			summary, _ := op["summary"].(string)
			tag := ""
			if tags, ok := op["tags"].([]any); ok && len(tags) > 0 {
				tag, _ = tags[0].(string)
			}
			i, ok := order[tag]
			if !ok {
				continue
			}
			out[i].Ops = append(out[i].Ops, homeOp{Method: strings.ToUpper(m), Path: p, Summary: summary, Access: access})
		}
	}
	return out
}()

type homePageData struct {
	homeInfo
	Groups []homeGroup
}

func (h *handlers) home(w http.ResponseWriter, r *http.Request) {
	info := h.homeInfo(r)
	if wantsJSON(r) {
		httpx.WriteJSON(w, http.StatusOK, info)
		return
	}
	var b bytes.Buffer
	if err := homePage.Execute(&b, homePageData{homeInfo: info, Groups: groups}); err != nil {
		internalError(w, err)
		return
	}
	hd := w.Header()
	// styles inline; the one script is /home.js from this host, and it may only call this host
	hd.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; connect-src 'self'; style-src 'unsafe-inline'; img-src 'self' data:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	hd.Set("Content-Type", "text/html; charset=utf-8")
	hd.Set("Cache-Control", "public, max-age=60")
	_, _ = w.Write(b.Bytes())
}

// homeScript is the status page's script: live health, the endpoint checks and the explorer's search.
func (h *handlers) homeScript(w http.ResponseWriter, _ *http.Request) {
	hd := w.Header()
	hd.Set("Content-Type", "text/javascript; charset=utf-8")
	hd.Set("Cache-Control", "public, max-age=300")
	_, _ = w.Write(homeJS)
}

// openAPI serves the contract itself.
func (h *handlers) openAPI(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=300")
	_, _ = w.Write(spec.OpenAPI)
}

//go:embed home.js
var homeJS []byte

//go:embed home.html
var homeHTML string

var homePage = template.Must(template.New("home").Funcs(template.FuncMap{
	"mode": func(s *homeStatus) string {
		switch {
		case s == nil:
			return "Status unavailable"
		case !s.MoneyMoves:
			return "Money operations are stopped"
		case len(s.Paused) > 0:
			return "Running, with some operations paused"
		case s.RealMoney:
			return "Live with real money"
		default:
			return "Running (test money)"
		}
	},
	"ok":    func(s *homeStatus) bool { return s != nil && s.MoneyMoves && len(s.Paused) == 0 },
	"join":  func(xs []string) string { return strings.Join(xs, ", ") },
	"lower": strings.ToLower,
}).Parse(homeHTML))
