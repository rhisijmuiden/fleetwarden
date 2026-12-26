package mail

import (
	"bytes"
	"html/template"
	"regexp"
	"strings"
)

// Brand is the white-label information used in e-mails.
type Brand struct {
	Product string
	Color   string
	URL     string
}

var hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

var texts = map[string]map[string]string{
	"en": {
		"test.subject":             "{{product}} test e-mail",
		"test.body":                "This is a test e-mail from {{product}}. Your mail server settings work.",
		"update_failed.subject":    "{{product}} update failed",
		"update_failed.body":       "Updating {{product}} to version {{version}} failed and was rolled back: {{detail}}",
		"update_success.subject":   "{{product}} updated to {{version}}",
		"update_success.body":      "{{product}} was updated to version {{version}}.",
		"appliance_failed.subject": "{{product}} appliance update failed",
		"appliance_failed.body":    "Updating the operating system packages of the {{product}} server failed. Open Administration > Appliance for the log. Details: {{detail}}",
		"backup_failed.subject":    "{{product}} backup failed",
		"backup_failed.body":       "A backup of {{product}} failed. Check the backup locations in the web interface. Details: {{detail}}",
		"restore_success.subject":  "{{product}} restored from a backup",
		"restore_success.body":     "{{product}} was restored from backup {{snapshot}}. {{detail}}",
		"restore_failed.subject":   "{{product}} restore failed",
		"restore_failed.body":      "Restoring {{product}} from backup {{snapshot}} failed; the previous state was kept. Details: {{detail}}",
		"alert.subject":            "{{product}} alert: {{summary}}",
		"alert.body":               "The alert rule \"{{name}}\" found a problem:",
		"alert.footer":             "You receive this e-mail because you are a recipient of the alert rule \"{{name}}\" in {{product}}.",
		"alert_resolved.subject":   "{{product}} resolved: {{summary}}",
		"alert_resolved.body":      "These alerts of the rule \"{{name}}\" are resolved:",
		"alert_resolved.footer":    "You receive this e-mail because you are a recipient of the alert rule \"{{name}}\" in {{product}}.",
		"report.subject":           "{{product}} report: {{name}}",
		"report.body":              "Your scheduled report \"{{name}}\" ({{scope}}) is attached. Generated on {{date}}.",
		"report.footer":            "You receive this e-mail because you are a recipient of the scheduled report \"{{name}}\" in {{product}}.",
		"ss_request.subject":       "{{product}}: {{user}} asks to install {{name}}",
		"ss_request.body":          "{{user}} on {{device}} asks to install {{name}} from the self-service catalog. Approve or reject the request under Self-service in {{product}}.",
		"ss_request.footer":        "You receive this e-mail because you are a recipient of self-service notifications in {{product}}.",
		"help_request.subject":     "{{product}} help request: {{subject}}",
		"help_request.body":        "{{user}} on {{device}} asks for help:",
		"help_request.footer":      "You receive this e-mail because you are a recipient of self-service notifications in {{product}}.",
		"footer":                   "You receive this e-mail because you are an administrator of {{product}}.",
		"open":                     "Open {{product}}",
	},
	"nl": {
		"test.subject":             "Testmail van {{product}}",
		"test.body":                "Dit is een testmail van {{product}}. Je mailserverinstellingen werken.",
		"update_failed.subject":    "Update van {{product}} mislukt",
		"update_failed.body":       "De update van {{product}} naar versie {{version}} is mislukt en teruggedraaid: {{detail}}",
		"update_success.subject":   "{{product}} bijgewerkt naar {{version}}",
		"update_success.body":      "{{product}} is bijgewerkt naar versie {{version}}.",
		"appliance_failed.subject": "Update van de {{product}}-appliance mislukt",
		"appliance_failed.body":    "Het bijwerken van de besturingssysteempakketten van de {{product}}-server is mislukt. Open Administratie > Appliance voor het logboek. Details: {{detail}}",
		"backup_failed.subject":    "Backup van {{product}} mislukt",
		"backup_failed.body":       "Een backup van {{product}} is mislukt. Controleer de backuplocaties in de webinterface. Details: {{detail}}",
		"restore_success.subject":  "{{product}} teruggezet vanuit een backup",
		"restore_success.body":     "{{product}} is teruggezet vanuit backup {{snapshot}}. {{detail}}",
		"restore_failed.subject":   "Terugzetten van {{product}} mislukt",
		"restore_failed.body":      "Het terugzetten van {{product}} vanuit backup {{snapshot}} is mislukt; de vorige toestand is behouden. Details: {{detail}}",
		"alert.subject":            "{{product}}-melding: {{summary}}",
		"alert.body":               "De meldingsregel \"{{name}}\" vond een probleem:",
		"alert.footer":             "Je ontvangt deze e-mail omdat je ontvanger bent van de meldingsregel \"{{name}}\" in {{product}}.",
		"alert_resolved.subject":   "{{product}} opgelost: {{summary}}",
		"alert_resolved.body":      "Deze meldingen van de regel \"{{name}}\" zijn opgelost:",
		"alert_resolved.footer":    "Je ontvangt deze e-mail omdat je ontvanger bent van de meldingsregel \"{{name}}\" in {{product}}.",
		"report.subject":           "{{product}}-rapport: {{name}}",
		"report.body":              "In de bijlage vind je het geplande rapport \"{{name}}\" ({{scope}}). Gemaakt op {{date}}.",
		"report.footer":            "Je ontvangt deze e-mail omdat je ontvanger bent van het geplande rapport \"{{name}}\" in {{product}}.",
		"ss_request.subject":       "{{product}}: {{user}} vraagt om {{name}}",
		"ss_request.body":          "{{user}} op {{device}} vraagt om {{name}} uit de selfservicecatalogus te installeren. Keur de aanvraag goed of af onder Selfservice in {{product}}.",
		"ss_request.footer":        "Je ontvangt deze e-mail omdat je ontvanger bent van selfservicemeldingen in {{product}}.",
		"help_request.subject":     "{{product}}-hulpvraag: {{subject}}",
		"help_request.body":        "{{user}} op {{device}} vraagt om hulp:",
		"help_request.footer":      "Je ontvangt deze e-mail omdat je ontvanger bent van selfservicemeldingen in {{product}}.",
		"footer":                   "Je ontvangt deze e-mail omdat je beheerder bent van {{product}}.",
		"open":                     "{{product}} openen",
	},
}

func tr(lang, key string, vars map[string]string) string {
	t, ok := texts[lang][key]
	if !ok {
		t = texts["en"][key]
	}
	for k, v := range vars {
		t = strings.ReplaceAll(t, "{{"+k+"}}", v)
	}
	return t
}

var layout = template.Must(template.New("mail").Parse(`<!doctype html>
<html lang="{{.Lang}}"><body style="margin:0;background:#f7f8fb;font-family:Geist,Segoe UI,Arial,sans-serif;color:#0b1020">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0"><tr><td align="center" style="padding:32px 16px">
<table role="presentation" width="560" cellpadding="0" cellspacing="0" style="max-width:560px;background:#fff;border-radius:14px;border:1px solid #e4e7ef">
<tr><td style="padding:20px 28px;border-bottom:3px solid {{.Color}};font-size:18px;font-weight:600">{{.Product}}</td></tr>
<tr><td style="padding:28px;font-size:15px;line-height:1.6">{{.Body}}
{{if .Facts}}<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:20px 0 0;border-collapse:collapse;font-size:14px">
{{range .Facts}}<tr><td style="padding:8px 0;border-bottom:1px solid #e4e7ef;color:#5a6178">{{.Label}}</td><td align="right" style="padding:8px 0;border-bottom:1px solid #e4e7ef;font-weight:600;{{if .Color}}color:{{.Color}}{{end}}">{{.Value}}</td></tr>
{{end}}</table>{{end}}
{{if .URL}}<p style="margin:24px 0 0"><a href="{{.URL}}" style="display:inline-block;background:{{.Color}};color:#fff;text-decoration:none;padding:10px 18px;border-radius:10px;font-weight:600">{{.Open}}</a></p>{{end}}
</td></tr>
<tr><td style="padding:16px 28px;border-top:1px solid #e4e7ef;font-size:12px;color:#5a6178">{{.Footer}}</td></tr>
</table></td></tr></table></body></html>`))

// Fact is one key figure shown as a row under the text of a message.
type Fact struct {
	Label string
	Value string
	Tone  string // "", "success", "warning" or "danger"
}

var toneColors = map[string]string{"success": "#08805c", "warning": "#a15a00", "danger": "#c93a14"}

// Render builds a branded message of the given kind in lang ("en" or "nl").
func Render(kind, lang, to string, brand Brand, vars map[string]string) Message {
	return RenderFacts(kind, lang, to, brand, vars, nil)
}

// RenderFacts is Render with key figures under the text.
func RenderFacts(kind, lang, to string, brand Brand, vars map[string]string, facts []Fact) Message {
	if brand.Product == "" {
		brand.Product = "FleetWarden"
	}
	if !hexColor.MatchString(brand.Color) {
		brand.Color = "#6d4aff" // Kudde violet, branding/kudde
	}
	v := map[string]string{"product": brand.Product}
	for k, val := range vars {
		v[k] = val
	}
	subject := tr(lang, kind+".subject", v)
	body := tr(lang, kind+".body", v)
	footer := tr(lang, "footer", v)
	if _, ok := texts["en"][kind+".footer"]; ok {
		footer = tr(lang, kind+".footer", v)
	}
	type factView struct{ Label, Value, Color string }
	var fv []factView
	for _, f := range facts {
		fv = append(fv, factView{f.Label, f.Value, toneColors[f.Tone]})
	}
	var html bytes.Buffer
	_ = layout.Execute(&html, map[string]any{
		"Lang": lang, "Color": brand.Color, "Product": brand.Product, "Body": body, "Facts": fv,
		"URL": brand.URL, "Open": tr(lang, "open", v), "Footer": footer,
	})
	text := body + "\n\n"
	for _, f := range facts {
		text += f.Label + ": " + f.Value + "\n"
	}
	if len(facts) > 0 {
		text += "\n"
	}
	if brand.URL != "" {
		text += brand.URL + "\n\n"
	}
	text += "-- \n" + footer + "\n"
	return Message{To: to, Subject: subject, Text: text, HTML: html.String()}
}
