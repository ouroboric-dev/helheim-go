package helheim

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
)

// The names the template's own code reads from the environment, found in its non-test Go files.
func templateEnvNames(t *testing.T) []string {
	t.Helper()
	re := regexp.MustCompile(`os\.(?:Getenv|LookupEnv)\("([A-Z][A-Z0-9_]*)"\)`)
	seen := map[string]bool{}
	err := filepath.WalkDir(filepath.Join("templates", "api"), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, m := range re.FindAllStringSubmatch(string(b), -1) {
			seen[m[1]] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for n := range seen {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// Settings a product's code reads, which the template's code does not read yet. DATA_DIR and the S3_* names come
// from the client gallery's API (its outbox folder and its object store); a product built on this template adds
// the code that reads them. When the template reads one itself, move it out of this list: the test below fails
// on a name that is in both, so the list cannot go stale.
var readByTheProductsCode = []string{"DATA_DIR", "S3_ENDPOINT", "S3_REGION", "S3_BUCKET", "S3_ACCESS_KEY_ID", "S3_SECRET_ACCESS_KEY"}

func TestThePackListsTheRuntimeSettingsOfTheLeaf(t *testing.T) {
	p, err := schema.LoadPack(".")
	if err != nil {
		t.Fatal(err)
	}
	type want struct {
		form           schema.SettingForm
		value, need, f string
	}
	wants := map[string]want{
		"PORT":                 {schema.SettingValue, "8080", "", ""},
		"DATABASE_URL":         {schema.SettingNeed, "", "postgres", "postgres://postgres@{host}:{port}/app?sslmode=disable"},
		"DATA_DIR":             {schema.SettingValue, "/data", "", ""},
		"S3_ENDPOINT":          {schema.SettingNeed, "", "s3", "http://{host}:{port}"},
		"S3_REGION":            {schema.SettingValue, "us-east-1", "", ""},
		"S3_BUCKET":            {schema.SettingValue, "ygg-store", "", ""},
		"S3_ACCESS_KEY_ID":     {schema.SettingSecret, "", "", ""},
		"S3_SECRET_ACCESS_KEY": {schema.SettingSecret, "", "", ""},
	}
	if len(p.Settings) != len(wants) {
		t.Errorf("%d settings, want %d", len(p.Settings), len(wants))
	}
	for name, w := range wants {
		s, ok := p.Settings[name]
		if !ok {
			t.Errorf("settings lacks %s", name)
			continue
		}
		if s.Form() != w.form || s.Value != w.value || s.Need != w.need || s.Format != w.f {
			t.Errorf("settings.%s = %+v, want %+v", name, s, w)
		}
	}
}

func TestEverySettingIsReadByTheTemplateOrNamedAsReadByTheProduct(t *testing.T) {
	p, err := schema.LoadPack(".")
	if err != nil {
		t.Fatal(err)
	}
	read := templateEnvNames(t)
	for _, n := range []string{"DATABASE_URL", "PORT", "HOST"} {
		if !slices.Contains(read, n) {
			t.Errorf("the template's code no longer reads %s; update this test and the settings with it", n)
		}
	}
	for name := range p.Settings {
		inTemplate, inProduct := slices.Contains(read, name), slices.Contains(readByTheProductsCode, name)
		switch {
		case inTemplate && inProduct:
			t.Errorf("%s is read by the template now; take it out of readByTheProductsCode", name)
		case !inTemplate && !inProduct:
			t.Errorf("setting %s is read by neither the template's code nor the product's list", name)
		}
	}
	for _, name := range readByTheProductsCode {
		if _, ok := p.Settings[name]; !ok {
			t.Errorf("%s is named as read by the product's code but is not a setting", name)
		}
	}
}

// ciStep returns the run line of the step called name in the template's ci.yml (a one-line run).
func ciStep(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("templates", "api", ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^      - name: ` + regexp.QuoteMeta(name) + `\n(?:        [^\n]*\n)*?        run: ([^\n>|][^\n]*)\n`).FindStringSubmatch(string(b))
	if m == nil {
		t.Fatalf("ci.yml has no step %q with a one-line run", name)
	}
	return strings.TrimSpace(m[1])
}

// leaf.make is the commands of the ci.yml steps that run in the plain dev image: gofmt, vet and test. The
// golangci-lint step downloads its binary in CI, the integration step needs a Postgres and govulncheck needs the
// network, so they stay with CI (and with the checks image of a later piece), not with `make lint` and `make test`.
// `make test` needs no database: the integration test is behind a build tag and skips without YGG_DATABASE_URL.
func TestLeafMakeEqualsTheCIRunLines(t *testing.T) {
	p, err := schema.LoadPack(".")
	if err != nil {
		t.Fatal(err)
	}
	if p.Leaf == nil || p.Leaf.Make == nil {
		t.Fatal("the leaf recipe has no make")
	}
	if want := ciStep(t, "gofmt") + " && " + ciStep(t, "vet"); p.Leaf.Make.Lint != want {
		t.Errorf("leaf.make.lint = %q, want the gofmt and vet steps of ci.yml: %q", p.Leaf.Make.Lint, want)
	}
	if want := ciStep(t, "test"); p.Leaf.Make.Test != want {
		t.Errorf("leaf.make.test = %q, want the test step of ci.yml: %q", p.Leaf.Make.Test, want)
	}
}

func readTemplateFile(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("templates", "api", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestTheProductContainerfileIsTwoStagesPinnedByDigest(t *testing.T) {
	text := readTemplateFile(t, "Containerfile")
	froms := fromLine.FindAllStringSubmatch(text, -1)
	if len(froms) != 2 {
		t.Fatalf("%d FROM lines, want two stages", len(froms))
	}
	for _, f := range froms {
		if !digestRef.MatchString(f[1]) {
			t.Errorf("FROM %s is not pinned by digest", f[1])
		}
	}
	dc := readTemplateFile(t, filepath.Join(".devcontainer", "devcontainer.json"))
	if img := regexp.MustCompile(`"image":\s*"([^"]+)"`).FindStringSubmatch(dc); img == nil || froms[0][1] != img[1] {
		t.Errorf("the first stage is %s, want the dev container's image %v", froms[0][1], img)
	}
	const distroless = "gcr.io/distroless/static-debian12:nonroot@sha256:52dcfbabb7457ea47c82f6e13af8c8a4a1d9f7b0145142b3ecab20f2b888411d"
	if froms[1][1] != distroless {
		t.Errorf("the second stage is %s, want %s", froms[1][1], distroless)
	}
	for _, want := range []string{
		"COPY go.mod go.sum ./\nRUN go mod download\nCOPY . .",
		"OUT=/out ./release.sh",
		"COPY --from=build /out/api /api",
		"--chown=65532:65532",
		"/data",
		"ENV PORT=8080 DATA_DIR=/data",
		"EXPOSE 8080",
		`ENTRYPOINT ["/api"]`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the Containerfile lacks %q", want)
		}
	}
	if !regexp.MustCompile(`(?m)^FROM \S+ AS build$`).MatchString(text) {
		t.Error("the first stage is not named build")
	}
	if !strings.Contains(text, "COPY go.mod go.sum ./") || strings.Index(text, "go mod download") > strings.Index(text, "COPY . .") {
		t.Error("the modules are not downloaded before the rest of the leaf is copied")
	}
	if strings.Contains(text, "USER ") {
		t.Error("the nonroot tag already runs as 65532; the Containerfile needs no USER line")
	}
}

func TestTheDockerignoreKeepsTheContextSmall(t *testing.T) {
	text := readTemplateFile(t, ".dockerignore")
	lines := strings.Fields(text)
	for _, want := range []string{".git", "node_modules", "bin", "coverage.out", "*.test"} {
		if !slices.Contains(lines, want) {
			t.Errorf(".dockerignore lacks %s", want)
		}
	}
	// The build needs these; ignoring them would break the image.
	for _, need := range []string{"go.mod", "go.sum", "release.sh", "cmd", "internal", "db"} {
		if slices.Contains(lines, need) || slices.Contains(lines, need+"/") {
			t.Errorf(".dockerignore leaves out %s, which the build needs", need)
		}
	}
}

// init copies the template folder whole, so the Containerfile and .dockerignore reach a new leaf with it; they are
// not in first_commit, which names only the files the product's first commit adds beyond the template.
func TestTheTemplateFolderCarriesTheProductFilesAndFirstCommitDoesNotRepeatThem(t *testing.T) {
	p, err := schema.LoadPack(".")
	if err != nil {
		t.Fatal(err)
	}
	dir := copyTemplate(t, "api")
	for _, name := range []string{"Containerfile", ".dockerignore"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("the copied template lacks %s: %v", name, err)
		}
		if slices.Contains(p.Leaf.FirstCommit, name) {
			t.Errorf("first_commit names %s, which the template copy already carries", name)
		}
	}
}
