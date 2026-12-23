package icons

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// ParsePackageID extracts a package full name from a Mole "package:..." id.
func ParsePackageID(id string) (string, bool) {
	const prefix = "package:"
	if len(id) <= len(prefix) || !strings.EqualFold(id[:len(prefix)], prefix) {
		return "", false
	}
	pkg := id[len(prefix):]
	if len(pkg) > 300 || strings.ContainsAny(pkg, `/\:`) || strings.Contains(pkg, "..") {
		return "", false
	}
	for _, r := range pkg {
		if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-') {
			return "", false
		}
	}
	return pkg, true
}

// logoNominal maps a manifest logo attribute to its base pixel size.
var logoNominal = map[string]int{
	"square44x44logo":   44,
	"square71x71logo":   71,
	"square150x150logo": 150,
	"square310x310logo": 310,
	"square310x150logo": 150,
	"wide310x150logo":   150,
	"logo":              50,
}

// logoOrder is the preference order of manifest logo attributes: the small
// app tile first, then larger tiles and the store logo.
var logoOrder = []string{
	"square44x44logo",
	"square150x150logo",
	"square71x71logo",
	"logo",
	"square310x310logo",
	"square310x150logo",
	"wide310x150logo",
}

// LogoRef is one logo path named by AppxManifest.xml plus its base size.
type LogoRef struct {
	RelPath string
	Nominal int
	Base    string // lower-case attribute name
}

type manifestXML struct {
	XMLName    xml.Name `xml:"Package"`
	Properties struct {
		Logo string `xml:"Logo"`
	} `xml:"Properties"`
	Applications struct {
		Application []struct {
			VisualElements struct {
				Attrs []xml.Attr `xml:",any,attr"`
			} `xml:"VisualElements"`
		} `xml:"Application"`
	} `xml:"Applications"`
}

// safeRelLogo rejects logo paths that are absolute, contain "..", a drive
// colon or a null byte; only a relative path inside the package is allowed.
func safeRelLogo(p string) bool {
	p = strings.TrimSpace(p)
	if p == "" || len(p) > 300 || strings.ContainsRune(p, 0) || strings.Contains(p, ":") {
		return false
	}
	if strings.HasPrefix(p, `\`) || strings.HasPrefix(p, "/") {
		return false
	}
	for _, part := range strings.FieldsFunc(p, func(r rune) bool { return r == '\\' || r == '/' }) {
		if part == ".." || part == "." {
			return false
		}
	}
	return true
}

func normRel(p string) string {
	return strings.ReplaceAll(strings.TrimSpace(p), `\`, `/`)
}

// ManifestLogos reads the logo candidates from an AppxManifest.xml, in
// preference order. Invalid XML or a missing Package element is an error.
func ManifestLogos(data []byte) ([]LogoRef, error) {
	var m manifestXML
	if err := xml.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	if !strings.EqualFold(m.XMLName.Local, "Package") {
		return nil, os.ErrInvalid
	}
	found := map[string]string{} // attr key -> rel path
	for _, app := range m.Applications.Application {
		for _, a := range app.VisualElements.Attrs {
			key := strings.ToLower(a.Name.Local)
			if _, wanted := logoNominal[key]; !wanted {
				continue
			}
			if _, seen := found[key]; seen {
				continue
			}
			if safeRelLogo(a.Value) {
				found[key] = normRel(a.Value)
			}
		}
	}
	if v := strings.TrimSpace(m.Properties.Logo); v != "" && safeRelLogo(v) {
		if _, seen := found["logo"]; !seen {
			found["logo"] = normRel(v)
		}
	}
	out := make([]LogoRef, 0, len(found))
	for _, key := range logoOrder {
		if rel, ok := found[key]; ok {
			out = append(out, LogoRef{RelPath: rel, Nominal: logoNominal[key], Base: key})
		}
	}
	return out, nil
}

// scoreLogoAsset rates one file in the logo folder for the wanted size and
// reports its natural pixel size.
func scoreLogoAsset(name, stem, baseExt string, nominal, want int) (score int, natural int, ok bool) {
	lower := strings.ToLower(name)
	stemLower := strings.ToLower(stem)
	ext := strings.ToLower(filepath.Ext(lower))
	if ext != ".png" && ext != ".ico" {
		return 0, 0, false
	}
	var qual string
	switch {
	case lower == strings.ToLower(stem+baseExt):
		qual = ""
	case strings.HasPrefix(lower, stemLower+"."):
		qual = lower[len(stemLower)+1 : len(lower)-len(ext)]
	default:
		return 0, 0, false
	}
	if baseExt != "" && ext != strings.ToLower(baseExt) && qual == "" {
		return 0, 0, false
	}
	natural = nominal
	target := 0
	scale := 0
	bonus := 0
	for _, tok := range strings.Split(qual, "_") {
		if tok == "" {
			continue
		}
		switch {
		case strings.HasPrefix(tok, "targetsize-"):
			if n, err := strconv.Atoi(tok[len("targetsize-"):]); err == nil && n > 0 {
				target = n
			}
		case strings.HasPrefix(tok, "scale-"):
			if n, err := strconv.Atoi(tok[len("scale-"):]); err == nil && n > 0 {
				scale = n
			}
		case tok == "altform-unplated":
			bonus -= 2
		case tok == "altform-lightunplated":
			bonus -= 1
		case strings.HasPrefix(tok, "contrast-"):
			bonus += 500
		default:
			bonus += 5
		}
	}
	if target > 0 {
		natural = target
	} else if scale > 0 {
		natural = nominal * scale / 100
	}
	if natural >= want {
		score = natural - want
	} else {
		score = (want-natural)*4 + 1000
	}
	score += bonus
	if ext == ".ico" {
		score += 20
	}
	return score, natural, true
}

// resolveLogo finds a logo variant inside its folder. met is true when the
// chosen file is at least want pixels in its natural size.
func resolveLogo(root string, logo LogoRef, want int, listDir func(string) ([]string, error)) (path string, met bool, ok bool) {
	if !safeRelLogo(logo.RelPath) {
		return "", false, false
	}
	rel := normRel(logo.RelPath)
	dirRel := filepath.Dir(filepath.FromSlash(rel))
	base := filepath.Base(filepath.FromSlash(rel))
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if stem == "" {
		return "", false, false
	}
	dir := root
	if dirRel != "." && dirRel != "" {
		dir = filepath.Join(root, dirRel)
	}
	names, err := listDir(dir)
	if err != nil {
		return "", false, false
	}
	bestScore := 0
	bestName := ""
	bestNatural := 0
	for i, name := range names {
		if i >= 5000 {
			break
		}
		sc, natural, valid := scoreLogoAsset(name, stem, ext, logo.Nominal, want)
		if !valid {
			continue
		}
		if bestName == "" || sc < bestScore || (sc == bestScore && strings.ToLower(name) < strings.ToLower(bestName)) {
			bestScore, bestName, bestNatural = sc, name, natural
		}
	}
	if bestName == "" {
		return "", false, false
	}
	return filepath.Join(dir, bestName), bestNatural >= want, true
}

// ResolveLogoPath looks in the package folder for the best scale/targetsize
// variant of one logo. listDir returns file names in a folder.
func ResolveLogoPath(root string, logo LogoRef, want int, listDir func(string) ([]string, error)) (string, bool) {
	p, _, ok := resolveLogo(root, logo, want, listDir)
	return p, ok
}

// ResolveLogoBest tries every manifest logo in preference order. A logo that
// has a variant at least as large as want wins over one that is only smaller;
// otherwise the first logo that resolves at all is used.
func ResolveLogoBest(root string, logos []LogoRef, want int, listDir func(string) ([]string, error)) (string, bool) {
	fallback := ""
	for _, logo := range logos {
		p, met, ok := resolveLogo(root, logo, want, listDir)
		if !ok {
			continue
		}
		if met {
			return p, true
		}
		if fallback == "" {
			fallback = p
		}
	}
	return fallback, fallback != ""
}

// osListDir lists a folder with a bounded number of entries.
func osListDir(dir string) ([]string, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	names, err := f.Readdirnames(2000)
	if err != nil && len(names) == 0 {
		return nil, err
	}
	return names, nil
}
