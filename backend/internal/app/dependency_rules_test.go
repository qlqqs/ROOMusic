package app

import (
	"go/build"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const (
	backendPrefix  = "github.com/qlqq/roomusic/backend/"
	internalPrefix = backendPrefix + "internal/"
)

// packageRule 规定一个 internal 包允许依赖的内部包（相对 internal/ 的路径），以及是否可以使用 net/http。
type packageRule struct {
	imports []string
	http    bool
}

// packageRules 是后端包的依赖方向合同（见 .trellis/spec/backend/directory-structure.md）：
// 平台包是叶子；能力核心（catalog、library、parser）不含 HTTP；跨能力只经公开合同；
// 各 httpapi 包只依赖本能力、identity 与 platform，且彼此不导入；只有 app 可以装配全部。
// 新增包必须先在这里声明规则，测试才会通过。
var packageRules = map[string]packageRule{
	"apicontract":                       {},
	"inbox":                             {imports: []string{"platform/revisioncache", "apicontract", "catalog", "catalog/governance", "operations", "curation"}},
	"inbox/httpapi":                     {imports: []string{"platform/i18n", "inbox", "identity", "platform/httpserver"}, http: true},
	"scrobbling":                        {imports: []string{"catalog", "platform/buildinfo", "platform/egress", "platform/secret", "platform/uuid", "sources"}, http: true},
	"scrobbling/httpapi":                {imports: []string{"platform/i18n", "identity", "platform/egress", "platform/httpserver", "scrobbling"}, http: true},
	"updatecheck":                       {imports: []string{"platform/buildinfo", "platform/egress", "sources"}, http: true},
	"updatecheck/httpapi":               {imports: []string{"platform/i18n", "identity", "updatecheck", "platform/httpserver"}, http: true},
	"insights":                          {imports: []string{"insights/schema", "platform/egress", "sources"}, http: true},
	"insights/httpapi":                  {imports: []string{"platform/i18n", "identity", "insights", "platform/httpserver"}, http: true},
	"insights/schema":                   {imports: []string{"platform/uuid", "platform/buildinfo"}},
	"plugins/runtime":                   {imports: []string{"platform/i18n"}},
	"plugins/runtime/runtimetest":       {},
	"plugins":                           {imports: []string{"platform/i18n", "plugins/runtime", "sources"}},
	"plugins/httpapi":                   {imports: []string{"platform/i18n", "identity", "platform/httpserver", "plugins"}, http: true},
	"platform/diagnostics":              {imports: []string{"platform/buildinfo", "platform/postgres"}},
	"platform/diagnostics/clientevents": {imports: []string{"platform/diagnostics", "platform/buildinfo"}},
	"platform/diagnostics/httpapi":      {imports: []string{"ptp", "platform/i18n", "identity", "platform/diagnostics", "platform/diagnostics/clientevents", "platform/httpserver"}, http: true},
	"platform/diagnostics/stewardtools": {imports: []string{"platform/diagnostics", "platform/diagnostics/clientevents", "platform/i18n", "steward/tool"}},
	"backup/stewardtools":               {imports: []string{"platform/i18n", "backup", "steward/tool"}},
	"identity/stewardtools":             {imports: []string{"platform/i18n", "identity", "platform/uuid", "steward/tool"}},
	"playback/stewardtools":             {imports: []string{"catalog", "platform/uuid", "playback", "playback/analysis", "steward/tool"}},
	"dspsettings/stewardtools":          {imports: []string{"dspsettings", "platform/uuid", "steward/tool", "zones"}},
	"zones/stewardtools":                {imports: []string{"catalog", "zones", "zones/queue", "platform/uuid", "steward/tool"}},
	"listening/stewardtools":            {imports: []string{"listening", "platform/uuid", "steward/tool"}},
	"personal/stewardtools":             {imports: []string{"personal", "platform/uuid", "steward/tool"}},
	"catalog/governance/stewardtools":   {imports: []string{"platform/i18n", "catalog", "catalog/governance", "operations", "platform/uuid", "steward/tool"}},
	"catalog/stewardtools":              {imports: []string{"platform/i18n", "catalog", "catalog/governance", "catalog/internal/libraryfilter", "platform/uuid", "steward/tool"}},
	"library/stewardtools":              {imports: []string{"platform/i18n", "library", "platform/uuid", "steward/tool"}},
	"operations/stewardtools":           {imports: []string{"platform/i18n", "operations", "platform/uuid", "steward/tool"}},
	"steward/web":                       {imports: []string{"identity", "platform/buildinfo", "platform/uuid", "platform/egress", "sources", "sources/musicbrainz", "sources/coverartarchive", "steward/runtime", "platform/secret", "steward/tool"}, http: true},
	"steward/reports":                   {imports: []string{"platform/buildinfo", "platform/diagnostics", "platform/egress", "platform/postgres", "platform/uuid", "steward/tool"}, http: true},
	"steward/provider":                  {imports: []string{"apicontract", "platform/egress"}, http: true},
	"steward/httpapi":                   {imports: []string{"platform/i18n", "apicontract", "steward/memory", "steward/reports", "platform/diagnostics", "identity", "platform/httpserver", "platform/uuid", "platform/egress", "steward/provider", "steward/runtime", "platform/secret", "steward/tool", "steward/token", "steward/web"}, http: true},
	"steward/token":                     {imports: []string{"identity", "platform/uuid"}},
	"steward/token/bearer":              {imports: []string{"platform/i18n", "platform/httpserver", "identity", "steward/token"}, http: true},
	"steward/mcp":                       {imports: []string{"platform/i18n", "platform/uuid", "steward/token/bearer", "platform/buildinfo", "platform/httpserver", "steward/token", "steward/tool"}, http: true},
	"steward/memory":                    {imports: []string{"platform/uuid", "steward/tool"}},
	"steward/runtime":                   {imports: []string{"platform/i18n", "steward/memory", "platform/uuid", "steward/provider", "steward/skills", "steward/tool"}},
	"steward/apitools":                  {imports: []string{"platform/i18n", "apicontract", "catalog", "identity", "platform/diagnostics", "steward/tool"}, http: true},
	"steward/skills":                    {imports: []string{"identity", "steward/tool"}},
	"upstreammock":                      {imports: []string{"catalog/metadata", "catalog/textnorm", "insights/schema", "platform/uuid"}, http: true},
	"recommend":                         {imports: []string{"catalog", "listening", "personal", "similar"}},
	"recommend/httpapi":                 {imports: []string{"identity", "platform/httpserver", "platform/i18n", "recommend", "similar"}, http: true},
	"similar":                           {imports: []string{"catalog", "playback/sonic"}},
	"similar/httpapi":                   {imports: []string{"catalog", "identity", "platform/httpserver", "platform/i18n", "platform/uuid", "similar"}, http: true},
	"subsonic/protocol":                 {http: true},
	"subsonic":                          {imports: []string{"catalog", "subsonic/protocol"}},
	"subsonic/auth":                     {imports: []string{"identity", "platform/secret", "subsonic/protocol"}},
	"subsonic/httpapi":                  {imports: []string{"platform/shortcache", "platform/i18n", "similar", "catalog", "catalog/artwork", "identity", "listening", "personal", "playback", "playback/render", "zones", "platform/uuid", "platform/httpserver", "subsonic", "subsonic/auth", "subsonic/protocol"}, http: true},
	"platform/revisioncache":            {},
	"platform/shortcache":               {},
	"platform/secret":                   {},
	"platform/pathutil":                 {},
	"platform/imagefit":                 {},
	"sources":                           {imports: []string{"platform/egress", "platform/buildinfo"}, http: true},
	"sources/coverartarchive":           {imports: []string{"sources", "sources/musicbrainz", "platform/uuid"}},
	"sources/acoustid":                  {imports: []string{"sources"}},
	"sources/wikidata":                  {imports: []string{"sources", "platform/uuid"}},
	"sources/commons":                   {imports: []string{"sources"}},
	"sources/wikipedia":                 {imports: []string{"sources"}},
	"sources/fanarttv":                  {imports: []string{"sources", "platform/uuid"}},
	"sources/theaudiodb":                {imports: []string{"sources", "platform/uuid"}},
	"sources/lrclib":                    {imports: []string{"sources"}},
	"sources/musicbrainz":               {imports: []string{"sources", "platform/uuid"}},
	"platform/egress":                   {http: true},
	"networkproxy":                      {imports: []string{"apicontract", "platform/egress", "platform/secret"}},
	"networkproxy/httpapi":              {imports: []string{"platform/i18n", "identity", "networkproxy", "platform/httpserver"}, http: true},
	"steward/tool":                      {imports: []string{"platform/i18n", "identity"}},
	"backup":                            {imports: []string{"platform/i18n", "platform/config", "platform/postgres"}},
	"backup/httpapi":                    {imports: []string{"platform/i18n", "backup", "identity", "platform/buildinfo", "platform/httpserver"}, http: true},
	"platform/buildinfo":                {},
	"platform/uuid":                     {},
	"platform/weborigin":                {},
	"platform/workpool":                 {},
	"platform/sysmem":                   {},
	"platform/config":                   {imports: []string{"platform/weborigin", "platform/buildinfo", "platform/sysmem"}},
	"platform/i18n":                     {},
	"platform/httpserver":               {imports: []string{"platform/i18n"}, http: true},
	"platform/postgres":                 {},
	"platform/postgres/postgrestest":    {imports: []string{"platform/uuid"}},
	"platform/postgres/embedded":        {imports: []string{"platform/config", "platform/diagnostics"}},
	"catalog/internal/releasesql":       {imports: []string{"platform/i18n", "catalog/internal/artistgraph", "catalog/textnorm"}},
	"catalog/internal/libraryfilter":    {imports: []string{"catalog/internal/releasesql"}},
	"catalog/classical":                 {},
	"catalog/fieldresolve":              {imports: []string{"platform/i18n", "catalog/metadata", "catalog/textnorm"}},
	"catalog/metadata":                  {},
	"catalog/textnorm":                  {},
	"catalog/internal/artistnames":      {imports: []string{"catalog/textnorm"}},
	"catalog/internal/artistgraph":      {imports: []string{"catalog/internal/artistnames", "catalog/internal/fieldlayers", "catalog/textnorm", "catalog/metadata", "catalog/internal/searchindex", "platform/uuid"}},
	"catalog/internal/projections":      {imports: []string{"catalog/internal/artistgraph", "catalog/internal/fieldlayers", "catalog/internal/searchindex"}},
	"catalog/internal/fieldlayers":      {imports: []string{"catalog/internal/artistnames", "catalog/metadata", "catalog/textnorm", "catalog/fieldresolve", "catalog/internal/writegate"}},
	"catalog/internal/writegate":        {},
	"catalog/internal/searchindex":      {imports: []string{"catalog/internal/fieldlayers", "catalog/textnorm", "catalog/metadata", "catalog/internal/releasesql"}},
	"catalog/testsupport":               {imports: []string{"catalog/artwork", "catalog/internal/writegate", "catalog/internal/fieldlayers", "catalog/internal/artistgraph", "catalog/internal/searchindex", "catalog/textnorm"}},
	"catalog/maintenance":               {imports: []string{"catalog/internal/fieldlayers", "catalog/internal/artistgraph", "catalog/textnorm", "catalog/internal/searchindex", "catalog/internal/writegate", "catalog/internal/projections"}},
	"catalog/artwork":                   {imports: []string{"platform/imagefit", "catalog/internal/fieldlayers", "catalog/internal/writegate"}},
	"catalog/ingest":                    {imports: []string{"catalog/internal/projections", "catalog/internal/fieldlayers", "catalog/classical", "catalog/textnorm", "catalog/internal/artistgraph", "catalog/metadata", "platform/uuid", "platform/workpool", "catalog/internal/searchindex", "catalog/internal/writegate"}},
	"catalog":                           {imports: []string{"platform/i18n", "platform/revisioncache", "catalog/fieldresolve", "catalog/internal/artistgraph", "catalog/internal/libraryfilter", "catalog/internal/writegate", "catalog/internal/releasesql", "platform/uuid", "catalog/metadata", "catalog/textnorm", "catalog/internal/searchindex"}},
	"catalog/governance":                {imports: []string{"platform/i18n", "platform/revisioncache", "platform/shortcache", "apicontract", "catalog/internal/projections", "catalog/fieldresolve", "catalog/internal/fieldlayers", "catalog/ingest", "personal/albumfavorites", "catalog/textnorm", "catalog/internal/artistgraph", "catalog", "catalog/internal/releasesql", "catalog/metadata", "operations", "platform/uuid", "catalog/internal/searchindex", "catalog/internal/writegate"}},
	"curation":                          {imports: []string{"platform/imagefit", "platform/i18n", "apicontract", "sources", "operations", "identity", "catalog", "catalog/artwork", "catalog/ingest", "catalog/metadata", "catalog/governance", "catalog/textnorm", "platform/uuid"}},
	"curation/model":                    {imports: []string{"platform/i18n", "curation", "curation/program", "catalog", "catalog/governance", "identity", "operations", "platform/uuid"}},
	"curation/stewardtools":             {imports: []string{"platform/i18n", "curation", "curation/program", "catalog", "catalog/governance", "operations", "platform/egress", "platform/uuid", "sources", "steward/tool"}, http: true},
	"curation/httpapi":                  {imports: []string{"platform/shortcache", "platform/i18n", "apicontract", "curation", "identity", "operations", "platform/httpserver", "platform/uuid"}, http: true},
	"curation/program":                  {imports: []string{"platform/i18n", "apicontract", "sources/musicbrainz", "curation", "catalog", "catalog/metadata", "catalog/textnorm", "operations", "sources", "platform/uuid"}},
	"operations":                        {imports: []string{"platform/i18n", "platform/shortcache", "platform/uuid"}},
	"operations/httpapi":                {imports: []string{"platform/i18n", "apicontract", "identity", "operations", "platform/httpserver", "platform/uuid"}, http: true},
	"library/parser":                    {imports: []string{"catalog/metadata", "catalog/classical", "playback/dsdio"}},
	"library/parser/parsertest":         {},
	"tagwriteback":                      {imports: []string{"library", "library/parser", "catalog", "catalog/fieldresolve", "catalog/artwork", "operations", "platform/postgres", "platform/uuid"}},
	"tagwriteback/stewardtools":         {imports: []string{"tagwriteback", "platform/uuid", "steward/tool"}},
	"library":                           {imports: []string{"platform/i18n", "platform/pathutil", "apicontract", "platform/imagefit", "catalog", "catalog/governance", "catalog/artwork", "catalog/ingest", "catalog/metadata", "library/parser", "platform/postgres", "platform/uuid", "platform/workpool"}},
	"dspsettings/irload":                {imports: []string{"dsp/src", "dsp/convolution", "playback/render/ffmpeg"}},
	"dsp/convolution":                   {imports: []string{"dsp/internal/fft"}},
	"dsp/internal/fft":                  {},
	"dsp/internal/refdata":              {},
	"dsp/src":                           {imports: []string{"dsp/internal/fft"}},
	"dsp/chain":                         {imports: []string{"dsp/leveling", "dsp/fade", "dsp/dither"}},
	"dsp/leveling":                      {},
	"dsp/fade":                          {},
	"dsp/dither":                        {},
	"dsp/downmix":                       {},
	"dsp/sdm":                           {},
	"dsp/sdm/internal/gen":              {},
	"dsp/dsd":                           {},
	"dsp/dsd/internal/gen":              {},
	"playback/dsdio":                    {imports: []string{"playback/dsdio/dst"}},
	"playback/dsdio/dst":                {},
	"playback/dsdio/dst/dsttest":        {imports: []string{"dsp/sdm"}},
	"playback/dsdpcm":                   {imports: []string{"playback/dsdio", "dsp/dsd", "dsp/src", "dsp/peq"}},
	"dsp/peq":                           {},
	"dspsettings":                       {imports: []string{"zones", "dsp/peq", "dsp/convolution", "dspsettings/opra", "dspsettings/irload", "platform/uuid"}},
	"dspsettings/httpapi":               {imports: []string{"platform/i18n", "dspsettings", "dspsettings/irload", "zones", "identity", "platform/httpserver", "platform/uuid"}, http: true},
	"dspsettings/opra":                  {},
	"playback/analysis":                 {imports: []string{"playback/sonic"}},
	"playback/sonic":                    {},
	"playback/render/ffmpeg":            {},
	"playback/render":                   {imports: []string{"zones", "dsp/chain", "dsp/leveling", "dsp/fade", "dsp/dither", "dsp/src", "dsp/downmix", "dsp/peq", "dsp/convolution", "playback/dsdio", "playback/dsdpcm", "playback/render/ffmpeg", "platform/uuid"}},
	"playback/fingerprint":              {},
	"playback":                          {imports: []string{"catalog", "library", "playback/analysis", "playback/dsdio", "playback/dsdpcm", "playback/fingerprint", "playback/sonic"}},
	"ptp":                               {imports: []string{"devices/lan", "devices/mdns"}},
	"devices/airplay":                   {imports: []string{"platform/i18n", "devices/airplay/bplist", "devices/airplay/hap", "devices/airplay/raop", "devices/airplay/rtp", "devices/airplay/rtsp", "devices/lan", "devices/mdns", "platform/uuid", "ptp", "platform/secret"}, http: true},
	"devices/airplay/rtp":               {imports: []string{"devices/lan"}},
	"devices/airplay/raop":              {imports: []string{"devices/airplay/rtp", "devices/airplay/rtsp"}, http: true},
	"devices/airplay/bplist":            {},
	"devices/airplay/hap":               {imports: []string{"devices/airplay/rtsp", "platform/uuid"}, http: true},
	"devices/airplay/rtsp":              {imports: []string{"devices/lan"}, http: true},
	"devices/lan":                       {imports: []string{"platform/i18n"}, http: true},
	"devices/mdns":                      {imports: []string{"devices/lan"}},
	"devices/cast/castv2":               {imports: []string{"devices/lan"}},
	"devices/cast":                      {imports: []string{"platform/i18n", "devices/cast/castv2", "devices/lan", "devices/mdns", "zones"}},
	"devices/slimproto":                 {imports: []string{"devices/lan", "zones"}},
	"devices/slimproto/slimtest":        {http: true},
	"devices/fakecast":                  {imports: []string{"devices/cast/castv2", "devices/lan", "devices/mdns", "platform/uuid"}, http: true},
	"devices/sonos":                     {},
	"devices/upnp":                      {imports: []string{"devices/lan", "devices/sonos", "zones"}, http: true},
	"devices":                           {imports: []string{"platform/i18n", "apicontract", "devices/airplay", "devices/airplay/hap", "devices/airplay/rtp", "devices/airplay/rtsp", "devices/cast", "devices/lan", "devices/slimproto", "devices/sonos", "devices/upnp", "identity", "platform/uuid", "ptp", "zones"}},
	"devices/httpapi":                   {imports: []string{"platform/i18n", "apicontract", "devices", "devices/airplay", "devices/cast", "devices/lan", "devices/upnp", "identity", "platform/httpserver"}, http: true},
	"devices/fakerenderer":              {imports: []string{"devices/lan", "devices/mdns", "devices/sonos", "platform/uuid"}, http: true},
	"zones/queue":                       {},
	"zones/httpapi":                     {imports: []string{"platform/i18n", "identity", "platform/httpserver", "platform/uuid", "zones"}, http: true},
	"zones/zonestest":                   {imports: []string{"zones"}},
	"zones":                             {imports: []string{"platform/i18n", "catalog", "platform/uuid", "zones/queue"}},
	"listening":                         {imports: []string{"catalog"}},
	"personal/albumfavorites":           {},
	"personal":                          {imports: []string{"catalog", "platform/i18n", "platform/uuid", "personal/albumfavorites"}},
	"personal/httpapi":                  {imports: []string{"platform/i18n", "identity", "personal", "platform/httpserver", "platform/uuid"}, http: true},
	"identity":                          {imports: []string{"platform/i18n", "platform/httpserver", "platform/weborigin"}, http: true},
	"identity/httpapi":                  {imports: []string{"platform/i18n", "identity", "platform/httpserver", "platform/uuid"}, http: true},
	"catalog/httpapi":                   {imports: []string{"platform/shortcache", "platform/i18n", "catalog", "catalog/artwork", "catalog/governance", "identity", "operations", "platform/httpserver", "platform/uuid"}, http: true},
	"library/upload":                    {imports: []string{"platform/i18n", "library", "platform/uuid"}},
	"library/httpapi":                   {imports: []string{"platform/i18n", "apicontract", "identity", "library", "library/upload", "platform/httpserver", "platform/uuid"}, http: true},
	"playback/httpapi":                  {imports: []string{"platform/i18n", "identity", "platform/httpserver", "platform/uuid", "playback"}, http: true},
	"listening/httpapi":                 {imports: []string{"platform/i18n", "identity", "listening", "platform/httpserver", "platform/uuid"}, http: true},
	"app": {imports: []string{"platform/shortcache", "recommend", "recommend/httpapi", "ptp", "similar", "similar/httpapi", "steward/reports", "platform/i18n", "inbox", "inbox/httpapi", "platform/pathutil", "steward/apitools", "networkproxy", "networkproxy/httpapi", "platform/egress", "subsonic/auth", "subsonic/httpapi", "insights", "insights/httpapi", "updatecheck", "updatecheck/httpapi", "platform/buildinfo", "plugins", "plugins/httpapi",
		"curation", "curation/program", "curation/httpapi", "curation/model", "curation/stewardtools", "steward/provider", "sources", "sources/acoustid", "playback/fingerprint", "sources/musicbrainz", "sources/coverartarchive", "sources/lrclib",
		"sources/wikidata", "sources/commons", "sources/wikipedia", "sources/fanarttv", "sources/theaudiodb",
		"platform/diagnostics", "platform/diagnostics/clientevents", "platform/diagnostics/httpapi", "platform/diagnostics/stewardtools", "backup/stewardtools", "identity/stewardtools", "playback/stewardtools", "dspsettings/stewardtools",
		"devices/airplay", "devices", "devices/httpapi", "zones/stewardtools", "listening/stewardtools", "personal/stewardtools", "scrobbling", "scrobbling/httpapi",
		"catalog/stewardtools", "catalog/governance/stewardtools", "library/stewardtools", "operations", "operations/stewardtools", "tagwriteback/stewardtools",
		"steward/httpapi", "steward/runtime", "platform/secret", "steward/tool",
		"steward/token", "steward/token/bearer", "steward/mcp", "steward/web", "steward/memory", "steward/skills",
		"dspsettings", "dspsettings/httpapi", "dspsettings/irload", "dsp/chain", "backup", "backup/httpapi", "zones", "zones/queue", "zones/httpapi",
		"catalog", "catalog/artwork", "catalog/governance", "catalog/httpapi", "catalog/maintenance", "identity", "identity/httpapi", "library", "library/httpapi", "library/upload", "listening", "listening/httpapi", "tagwriteback",
		"personal", "personal/httpapi", "operations/httpapi", "platform/config", "platform/httpserver", "playback", "playback/analysis", "playback/httpapi", "playback/render", "playback/render/ffmpeg",
	}, http: true},
}

func TestPackageDependencyDirections(t *testing.T) {
	internalDirectory := filepath.Join("..")
	found := map[string]bool{}
	err := filepath.WalkDir(internalDirectory, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || !entry.IsDir() {
			return walkErr
		}
		if entry.Name() == "testdata" {
			return filepath.SkipDir
		}
		pkg, importErr := build.ImportDir(path, 0)
		if importErr != nil {
			if _, none := importErr.(*build.NoGoError); none {
				return nil
			}
			return importErr
		}
		relative := filepath.ToSlash(strings.TrimPrefix(strings.TrimPrefix(path, internalDirectory), string(filepath.Separator)))
		rule, declared := packageRules[relative]
		if !declared {
			t.Errorf("package internal/%s has no dependency rule; declare it in packageRules", relative)
			return nil
		}
		found[relative] = true
		allowed := map[string]bool{}
		for _, item := range rule.imports {
			allowed[item] = true
		}
		for _, imported := range pkg.Imports {
			// DSP 也不能绕过 internal 规则导入迁移等项目包。
			if strings.HasPrefix(relative, "dsp/") && strings.HasPrefix(imported, backendPrefix) && !strings.HasPrefix(imported, internalPrefix) {
				t.Errorf("internal/%s must not import %s", relative, imported)
			}
			if imported == "net/http" && !rule.http {
				t.Errorf("internal/%s must not import net/http", relative)
			}
			if strings.HasPrefix(imported, internalPrefix) {
				name := strings.TrimPrefix(imported, internalPrefix)
				if !allowed[name] {
					t.Errorf("internal/%s must not import internal/%s", relative, name)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk internal packages: %v", err)
	}
	var missing []string
	for name := range packageRules {
		if !found[name] {
			missing = append(missing, name)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("dependency rules for packages that no longer exist: %v", missing)
	}
}
