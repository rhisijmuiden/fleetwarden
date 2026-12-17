package server

// The look of the tray's self-service window: colours, light or dark, the
// texts in the menu ("Managed by your IT department", contact line), the
// language every tray text is in, the page it opens on and the logo. The
// catalog carries it to the tray, already in the user's language; the logo
// only when the tray does not have it yet.
//
// Featured catalog items (shown first, under "Recommended") are kept here
// too, so the catalog needs no new column; the item endpoints set them.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"image"
	_ "image/jpeg" // logo formats
	_ "image/png"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

const (
	keySelfServiceLook = "selfservice-look"
	// maxLookLogo bounds the logo: it travels to every tray that opens the window.
	maxLookLogo     = 64 << 10
	maxLookLogoSide = 1024
)

// ssPair is a text in English and Dutch; empty uses the built-in text.
type ssPair struct {
	En string `json:"en"`
	Nl string `json:"nl"`
}

func (p ssPair) in(lang string) string {
	if lang == "nl" && p.Nl != "" {
		return p.Nl
	}
	if p.En != "" {
		return p.En
	}
	return p.Nl // only a Dutch text: better than none
}

func (p ssPair) clean(max int) ssPair {
	return ssPair{En: cleanText(p.En, max), Nl: cleanText(p.Nl, max)}
}

// ssLook is the stored appearance.
type ssLook struct {
	// Language: "auto" follows Windows, "en" or "nl" sets every tray text.
	Language string `json:"language"`
	// Theme: "system", "light" or "dark".
	Theme string `json:"theme"`
	// AccentColor and SidebarColor (#RRGGBB); empty follows the branding.
	AccentColor  string `json:"accentColor"`
	SidebarColor string `json:"sidebarColor"`
	// Title replaces the product name in the window; Subtitle "Self-service".
	Title     string `json:"title"`
	Subtitle  ssPair `json:"subtitle"`
	ManagedBy ssPair `json:"managedBy"`
	Welcome   ssPair `json:"welcome"`
	// Contact is a line under ManagedBy (phone, mailbox); ContactURL makes
	// it a link (https, http, mailto or tel).
	Contact    string `json:"contact"`
	ContactURL string `json:"contactUrl"`
	// StartTab: software, updates or help.
	StartTab string `json:"startTab"`
	// Logo is a PNG or JPEG data URL; LogoRev is set by the server.
	Logo    string `json:"logo"`
	LogoRev string `json:"logoRev"`
	// Featured lists the catalog items shown first.
	Featured []int64 `json:"featured"`
}

func defaultLook() ssLook {
	return ssLook{Language: "auto", Theme: "system", StartTab: "software", Featured: []int64{}}
}

func (s *Server) loadLook(ctx context.Context) ssLook {
	v := defaultLook()
	_ = s.st.GetSetting(ctx, keySelfServiceLook, &v)
	if v.Featured == nil {
		v.Featured = []int64{}
	}
	return v
}

// trayLang is the language of the tray texts: the one the IT department
// set, otherwise the user's.
func (l ssLook) trayLang(userLang string) string {
	if l.Language == "en" || l.Language == "nl" {
		return l.Language
	}
	return userLang
}

// forTray is the look for one tray; the logo goes along only when the tray
// has another revision.
func (l ssLook) forTray(lang, logoRev string) *agentproto.SelfServiceLook {
	out := &agentproto.SelfServiceLook{SidebarColor: l.SidebarColor, Title: l.Title, Subtitle: l.Subtitle.in(lang),
		ManagedBy: l.ManagedBy.in(lang), Contact: l.Contact, ContactURL: l.ContactURL, Welcome: l.Welcome.in(lang), StartTab: l.StartTab}
	if l.Language == "en" || l.Language == "nl" {
		out.Language = l.Language
	}
	if l.Theme == "light" || l.Theme == "dark" {
		out.Theme = l.Theme
	}
	if l.Logo != "" {
		out.LogoRev = l.LogoRev
		if logoRev != l.LogoRev {
			_, data, _ := strings.Cut(l.Logo, ",")
			out.Logo = data
		}
	}
	return out
}

// validLook cleans a look and returns an error code.
func validLook(l *ssLook) string {
	switch l.Language {
	case "auto", "en", "nl":
	case "":
		l.Language = "auto"
	default:
		return "invalid_language"
	}
	switch l.Theme {
	case "system", "light", "dark":
	case "":
		l.Theme = "system"
	default:
		return "invalid_theme"
	}
	switch l.StartTab {
	case "software", "updates", "help":
	case "":
		l.StartTab = "software"
	default:
		return "invalid_start_tab"
	}
	for _, c := range []*string{&l.AccentColor, &l.SidebarColor} {
		*c = strings.TrimSpace(*c)
		if *c != "" && !colorRE.MatchString(*c) {
			return "invalid_color"
		}
	}
	l.Title = cleanText(l.Title, 40)
	l.Subtitle = l.Subtitle.clean(40)
	l.ManagedBy = l.ManagedBy.clean(120)
	l.Welcome = ssPair{En: cleanOutput(l.Welcome.En, 300), Nl: cleanOutput(l.Welcome.Nl, 300)}
	l.Contact = cleanText(l.Contact, 120)
	l.ContactURL = strings.TrimSpace(l.ContactURL)
	if l.ContactURL != "" && !validContactURL(l.ContactURL) {
		return "invalid_contact_url"
	}
	l.LogoRev = ""
	if l.Logo != "" {
		rev, code := checkLogo(l.Logo)
		if code != "" {
			return code
		}
		l.LogoRev = rev
	}
	return ""
}

// validContactURL allows web pages, e-mail and phone links: the tray opens
// it with the shell, so nothing that runs a program.
func validContactURL(v string) bool {
	if len(v) > 300 {
		return false
	}
	u, err := url.Parse(v)
	if err != nil {
		return false
	}
	switch u.Scheme {
	case "https", "http":
		return u.Host != ""
	case "mailto", "tel":
		return u.Opaque != "" && !strings.ContainsAny(v, " \t\r\n\"")
	}
	return false
}

// checkLogo checks a PNG or JPEG data URL and returns its revision.
func checkLogo(v string) (string, string) {
	head, data, ok := strings.Cut(v, ",")
	if !ok || (head != "data:image/png;base64" && head != "data:image/jpeg;base64") {
		return "", "invalid_logo"
	}
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return "", "invalid_logo"
	}
	if len(raw) > maxLookLogo {
		return "", "logo_too_large"
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (format != "png" && format != "jpeg") || "data:image/"+format+";base64" != head {
		return "", "invalid_logo"
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxLookLogoSide || cfg.Height > maxLookLogoSide {
		return "", "invalid_logo"
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:8]), ""
}

// ssCategories names the categories of the software templates
// (internal/swtemplates) for the tray, so programs added in bulk get a
// readable category in the user's language.
var ssCategories = map[string][2]string{
	"browser":       {"Browsers", "Browsers"},
	"communication": {"Communication", "Communicatie"},
	"development":   {"Development", "Ontwikkeling"},
	"media":         {"Media", "Media"},
	"office":        {"Office", "Office"},
	"runtime":       {"Runtimes", "Runtimes"},
	"security":      {"Security", "Beveiliging"},
	"utility":       {"Utilities", "Hulpmiddelen"},
}

// catalogCategory is the category as the tray shows it.
func catalogCategory(lang, c string) string {
	if n, ok := ssCategories[c]; ok {
		if lang == "nl" {
			return n[1]
		}
		return n[0]
	}
	return c
}

// setFeatured adds an item to the featured list or takes it off.
func (s *Server) setFeatured(ctx context.Context, id int64, on bool) error {
	l := s.loadLook(ctx)
	has := slices.Contains(l.Featured, id)
	if has == on {
		return nil
	}
	if on {
		l.Featured = append(l.Featured, id)
	} else {
		l.Featured = slices.DeleteFunc(l.Featured, func(x int64) bool { return x == id })
	}
	return s.st.PutSetting(ctx, keySelfServiceLook, l)
}

// ---- web API ----

func (s *Server) handleGetSelfServiceLook(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.loadLook(r.Context()))
}

func (s *Server) handlePutSelfServiceLook(w http.ResponseWriter, r *http.Request) {
	var req ssLook
	if !decode(w, r, &req) {
		return
	}
	if code := validLook(&req); code != "" {
		apiError(w, http.StatusBadRequest, code)
		return
	}
	req.Featured = s.loadLook(r.Context()).Featured // the catalog sets these
	if err := s.st.PutSetting(r.Context(), keySelfServiceLook, req); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.audit(r, "selfservice.look", "", true, map[string]any{"language": req.Language, "theme": req.Theme, "accent": req.AccentColor,
		"sidebar": req.SidebarColor, "logo": req.LogoRev != ""})
	writeJSON(w, http.StatusOK, req)
}

// bulkItemsReq adds several library packages to the catalog at once.
type bulkItemsReq struct {
	PackageIDs []int64 `json:"packageIds"`
	// Category is used for every item; empty takes the package's category.
	Category string  `json:"category"`
	GroupIDs []int64 `json:"groupIds"`
	Approval bool    `json:"approval"`
	Featured bool    `json:"featured"`
}

type bulkItemsResult struct {
	Added   []store.SelfServiceItem `json:"added"`
	Skipped []string                `json:"skipped"` // already in the catalog
}

func (s *Server) handleBulkSelfServiceItems(w http.ResponseWriter, r *http.Request) {
	var req bulkItemsReq
	if !decode(w, r, &req) {
		return
	}
	ctx := r.Context()
	ids := []int64{}
	for _, id := range req.PackageIDs {
		if id > 0 && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		apiError(w, http.StatusBadRequest, "no_packages")
		return
	}
	shared := selfServiceItemReq{Category: req.Category, GroupIDs: req.GroupIDs}
	if code := s.validItem(ctx, &shared); code != "" {
		apiError(w, http.StatusBadRequest, code)
		return
	}
	items, err := s.st.ListSelfServiceItems(ctx)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if len(items)+len(ids) > maxSelfServiceItems {
		apiError(w, http.StatusBadRequest, "too_many_items")
		return
	}
	pkgs := make([]store.SoftwarePackage, 0, len(ids))
	for _, id := range ids {
		pkg, err := s.st.SoftwarePackageByID(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			apiError(w, http.StatusBadRequest, "unknown_package")
			return
		}
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		pkgs = append(pkgs, pkg)
	}
	u, _ := currentUser(r)
	out := bulkItemsResult{Added: []store.SelfServiceItem{}, Skipped: []string{}}
	for _, pkg := range pkgs {
		cat := shared.Category
		if cat == "" {
			cat = cleanText(pkg.Category, 60)
		}
		id, err := s.st.CreateSelfServiceItem(ctx, store.SelfServiceItem{PackageID: pkg.ID, Category: cat, GroupIDs: shared.GroupIDs,
			Approval: req.Approval, Enabled: true, CreatedBy: u.Username})
		if errors.Is(err, store.ErrConflict) {
			out.Skipped = append(out.Skipped, pkg.Name)
			continue
		}
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		if req.Featured {
			if err := s.setFeatured(ctx, id, true); err != nil {
				s.internalError(w, r, err)
				return
			}
		}
		item, err := s.st.SelfServiceItemByID(ctx, id)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		item.Featured = req.Featured
		out.Added = append(out.Added, item)
		s.audit(r, "selfservice.item_add", item.Name(), true, map[string]any{"item": id, "package": pkg.Name, "approval": req.Approval,
			"groups": shared.GroupIDs, "bulk": true})
	}
	writeJSON(w, http.StatusCreated, out)
}
