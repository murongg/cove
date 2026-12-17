package coveui

import (
	"embed"

	"cove/internal/components"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// icons holds parsed SVG vector assets once at package initialization so every
// frame reuses the parsed geometry without allocations.
type iconSet struct {
	logo         *ui.SVG
	logoMono     *ui.SVG
	plus         *ui.SVG
	minus        *ui.SVG
	search       *ui.SVG
	folder       *ui.SVG
	branch       *ui.SVG
	fork         *ui.SVG
	merge        *ui.SVG
	terminal     *ui.SVG
	check        *ui.SVG
	unreadDot    *ui.SVG
	hand         *ui.SVG
	chevronD     *ui.SVG
	chevronUp    *ui.SVG
	chevronL     *ui.SVG
	chevronR     *ui.SVG
	chevronsOut  *ui.SVG
	chevronsIn   *ui.SVG
	file         *ui.SVG
	fileCode     *ui.SVG
	fileDiff     *ui.SVG
	goal         *ui.SVG
	pause        *ui.SVG
	resume       *ui.SVG
	paperclip    *ui.SVG
	edit         *ui.SVG
	send         *ui.SVG
	closeX       *ui.SVG
	sun          *ui.SVG
	moon         *ui.SVG
	claude       *ui.SVG
	gemini       *ui.SVG
	antigravity  *ui.SVG
	external     *ui.SVG
	maximize     *ui.SVG
	split        *ui.SVG
	chatIcon     *ui.SVG
	pin          *ui.SVG
	unpin        *ui.SVG
	copyIcon     *ui.SVG
	closeOthers  *ui.SVG
	arrowRight   *ui.SVG
	arrowLeft    *ui.SVG
	arrowDown    *ui.SVG
	arrowUp      *ui.SVG
	noColor      *ui.SVG
	settings     *ui.SVG
	sliders      *ui.SVG
	paletteIcon  *ui.SVG
	bell         *ui.SVG
	schedule     *ui.SVG
	inbox        *ui.SVG
	inboxClear   *ui.SVG
	refresh      *ui.SVG
	download     *ui.SVG
	gauge        *ui.SVG
	shield       *ui.SVG
	info         *ui.SVG
	stopSquare   *ui.SVG
	trash        *ui.SVG
	panelLeft    *ui.SVG
	panelRight   *ui.SVG
	wrench       *ui.SVG
	brain        *ui.SVG
	listChecks   *ui.SVG
	pullRequest  *ui.SVG
	github       *ui.SVG
	gitlab       *ui.SVG
	alertCircle  *ui.SVG
	sparkles     *ui.SVG
	eyeOff       *ui.SVG
	gripVertical *ui.SVG
	ellipsis     *ui.SVG
	globe        *ui.SVG
	languages    *ui.SVG
	qrCode       *ui.SVG
	bot          *ui.SVG
}

var icons = loadIcons()

func mustSVG(src string) *ui.SVG {
	s, err := ui.ParseSVG([]byte(src))
	if err != nil {
		panic("coveui: invalid inline svg: " + err.Error())
	}
	return s
}

func loadIcons() iconSet {
	return iconSet{
		plus:         loadSVG("lucide/plus"),
		minus:        loadSVG("lucide/minus"),
		search:       loadSVG("lucide/search"),
		folder:       loadSVG("lucide/folder"),
		branch:       loadSVG("lucide/git-branch"),
		fork:         loadSVG("lucide/git-fork"),
		merge:        loadSVG("lucide/git-merge"),
		terminal:     loadSVG("lucide/terminal"),
		check:        loadSVG("lucide/check"),
		hand:         loadSVG("lucide/hand"),
		chevronD:     loadSVG("lucide/chevron-down"),
		chevronUp:    loadSVG("lucide/chevron-up"),
		chevronL:     loadSVG("lucide/chevron-left"),
		chevronR:     loadSVG("lucide/chevron-right"),
		chevronsOut:  loadSVG("lucide/chevrons-up-down"),
		chevronsIn:   loadSVG("lucide/chevrons-down-up"),
		file:         loadSVG("lucide/file"),
		fileCode:     loadSVG("lucide/file-code"),
		fileDiff:     loadSVG("lucide/file-diff"),
		goal:         loadSVG("lucide/target"),
		pause:        loadSVG("lucide/pause"),
		resume:       loadSVG("lucide/play"),
		paperclip:    loadSVG("lucide/paperclip"),
		edit:         loadSVG("lucide/pencil"),
		send:         loadSVG("lucide/send"),
		closeX:       loadSVG("lucide/x"),
		sun:          loadSVG("lucide/sun"),
		moon:         loadSVG("lucide/moon"),
		external:     loadSVG("lucide/external-link"),
		maximize:     loadSVG("lucide/maximize-2"),
		split:        loadSVG("lucide/columns-2"),
		chatIcon:     loadSVG("lucide/message-square"),
		pin:          loadSVG("lucide/pin"),
		unpin:        loadSVG("lucide/pin-off"),
		copyIcon:     loadSVG("lucide/copy"),
		closeOthers:  loadSVG("lucide/copy-x"),
		arrowRight:   loadSVG("lucide/arrow-right"),
		arrowLeft:    loadSVG("lucide/arrow-left"),
		arrowDown:    loadSVG("lucide/arrow-down"),
		arrowUp:      loadSVG("lucide/arrow-up"),
		noColor:      loadSVG("lucide/circle-slash"),
		settings:     loadSVG("lucide/settings"),
		sliders:      loadSVG("lucide/sliders-horizontal"),
		paletteIcon:  loadSVG("lucide/palette"),
		bell:         loadSVG("lucide/bell"),
		schedule:     loadSVG("lucide/calendar-clock"),
		inbox:        loadSVG("lucide/inbox"),
		refresh:      loadSVG("lucide/refresh-cw"),
		download:     loadSVG("lucide/download"),
		gauge:        loadSVG("lucide/gauge"),
		shield:       loadSVG("lucide/shield"),
		info:         loadSVG("lucide/info"),
		trash:        loadSVG("lucide/trash-2"),
		panelLeft:    loadSVG("lucide/panel-left"),
		panelRight:   loadSVG("lucide/panel-right"),
		wrench:       loadSVG("lucide/wrench"),
		brain:        loadSVG("lucide/brain"),
		listChecks:   loadSVG("lucide/list-checks"),
		pullRequest:  loadSVG("lucide/git-pull-request"),
		alertCircle:  loadSVG("lucide/circle-alert"),
		sparkles:     loadSVG("lucide/sparkles"),
		eyeOff:       loadSVG("lucide/eye-off"),
		gripVertical: loadSVG("lucide/grip-vertical"),
		ellipsis:     loadSVG("lucide/ellipsis"),
		globe:        loadSVG("lucide/globe"),
		languages:    loadSVG("lucide/languages"),
		qrCode:       loadSVG("lucide/qr-code"),
		bot:          loadSVG("lucide/bot"),

		inboxClear: mustSVG(`<svg viewBox="0 0 48 48" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M14 13h-1a4 4 0 0 0-3.7 2.5L4 28v9a4 4 0 0 0 4 4h32a4 4 0 0 0 4-4v-9l-5.3-12.5A4 4 0 0 0 35 13h-1"/><path d="M4 28h11l3 5h12l3-5h11M17 13l5 5L32 7"/></svg>`),
		unreadDot:  mustSVG(`<svg viewBox="0 0 24 24" fill="currentColor"><circle cx="12" cy="12" r="5"/></svg>`),
		stopSquare: mustSVG(`<svg viewBox="0 0 24 24" fill="currentColor"><rect x="6" y="6" width="12" height="12" rx="2.5"/></svg>`),

		// Cove "Worktree Fork" app emblem (Concept D): base commit node branching
		// into 3 parallel multi-agent worktree lanes forming a subtle C-inlet.
		// Shared userSpaceOnUse gradients keep rail-to-orb transitions seamless.
		logo:     mustSVG(`<svg viewBox="0 0 64 64" xmlns="http://www.w3.org/2000/svg"><defs><linearGradient id="cove-bg" x1="8" y1="2" x2="56" y2="62" gradientUnits="userSpaceOnUse"><stop offset="0" stop-color="#1E222D"/><stop offset="0.55" stop-color="#11131A"/><stop offset="1" stop-color="#090A0F"/></linearGradient><linearGradient id="cove-rim" x1="32" y1="2" x2="32" y2="62" gradientUnits="userSpaceOnUse"><stop offset="0" stop-color="#FFFFFF" stop-opacity="0.24"/><stop offset="0.4" stop-color="#FFFFFF" stop-opacity="0.06"/><stop offset="1" stop-color="#FFFFFF" stop-opacity="0.02"/></linearGradient><radialGradient id="cove-glow" cx="44" cy="18" r="34" gradientUnits="userSpaceOnUse"><stop offset="0" stop-color="#38BDF8" stop-opacity="0.20"/><stop offset="1" stop-color="#38BDF8" stop-opacity="0"/></radialGradient><linearGradient id="cove-top" x1="18" y1="32" x2="48.5" y2="18" gradientUnits="userSpaceOnUse"><stop offset="0" stop-color="#FFFFFF"/><stop offset="0.24" stop-color="#FFFFFF"/><stop offset="0.65" stop-color="#67D4FA"/><stop offset="1" stop-color="#29B6F6"/></linearGradient><linearGradient id="cove-bot" x1="18" y1="32" x2="48.5" y2="46" gradientUnits="userSpaceOnUse"><stop offset="0" stop-color="#FFFFFF"/><stop offset="0.24" stop-color="#FFFFFF"/><stop offset="0.65" stop-color="#C4B5FD"/><stop offset="1" stop-color="#9B7AF5"/></linearGradient><linearGradient id="cove-mid" x1="27.5" y1="32" x2="50" y2="32" gradientUnits="userSpaceOnUse"><stop offset="0" stop-color="#38BDF8"/><stop offset="0.55" stop-color="#2DD4BF"/><stop offset="1" stop-color="#34D399"/></linearGradient></defs><rect x="2" y="2" width="60" height="60" rx="15" fill="url(#cove-bg)"/><rect x="2" y="2" width="60" height="60" rx="15" fill="url(#cove-glow)"/><rect x="2.6" y="2.6" width="58.8" height="58.8" rx="14.4" fill="none" stroke="url(#cove-rim)" stroke-width="1.2"/><path d="M18 32C18 22.5 23.5 18 33 18H45" fill="none" stroke="url(#cove-top)" stroke-width="4.4" stroke-linecap="round"/><circle cx="45" cy="18" r="3.5" fill="url(#cove-top)"/><path d="M18 32C18 41.5 23.5 46 33 46H45" fill="none" stroke="url(#cove-bot)" stroke-width="4.4" stroke-linecap="round"/><circle cx="45" cy="46" r="3.5" fill="url(#cove-bot)"/><path d="M29.5 32H46.5" fill="none" stroke="url(#cove-mid)" stroke-width="4.4" stroke-linecap="round"/><circle cx="46.5" cy="32" r="3.5" fill="url(#cove-mid)"/><circle cx="18" cy="32" r="4.6" fill="#FFFFFF"/></svg>`),
		logoMono: mustSVG(`<svg viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><path d="M6 12C6 7.8 8.6 6 12.6 6H17.5" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round"/><path d="M6 12C6 16.2 8.6 18 12.6 18H17.5" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round"/><path d="M11 12H18" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round"/><circle cx="6" cy="12" r="2.3" fill="currentColor"/><circle cx="18" cy="6" r="1.7" fill="currentColor"/><circle cx="18.5" cy="12" r="1.7" fill="currentColor"/><circle cx="18" cy="18" r="1.7" fill="currentColor"/></svg>`),

		// Claude and Gemini color marks from LobeHub Icons.
		claude: mustSVG(`<svg viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><path d="M4.709 15.955l4.72-2.647.08-.23-.08-.128H9.2l-.79-.048-2.698-.073-2.339-.097-2.266-.122-.571-.121L0 11.784l.055-.352.48-.321.686.06 1.52.103 2.278.158 1.652.097 2.449.255h.389l.055-.157-.134-.098-.103-.097-2.358-1.596-2.552-1.688-1.336-.972-.724-.491-.364-.462-.158-1.008.656-.722.881.06.225.061.893.686 1.908 1.476 2.491 1.833.365.304.145-.103.019-.073-.164-.274-1.355-2.446-1.446-2.49-.644-1.032-.17-.619a2.97 2.97 0 01-.104-.729L6.283.134 6.696 0l.996.134.42.364.62 1.414 1.002 2.229 1.555 3.03.456.898.243.832.091.255h.158V9.01l.128-1.706.237-2.095.23-2.695.08-.76.376-.91.747-.492.584.28.48.685-.067.444-.286 1.851-.559 2.903-.364 1.942h.212l.243-.242.985-1.306 1.652-2.064.73-.82.85-.904.547-.431h1.033l.76 1.129-.34 1.166-1.064 1.347-.881 1.142-1.264 1.7-.79 1.36.073.11.188-.02 2.856-.606 1.543-.28 1.841-.315.833.388.091.395-.328.807-1.969.486-2.309.462-3.439.813-.042.03.049.061 1.549.146.662.036h1.622l3.02.225.79.522.474.638-.079.485-1.215.62-1.64-.389-3.829-.91-1.312-.329h-.182v.11l1.093 1.068 2.006 1.81 2.509 2.33.127.578-.322.455-.34-.049-2.205-1.657-.851-.747-1.926-1.62h-.128v.17l.444.649 2.345 3.521.122 1.08-.17.353-.608.213-.668-.122-1.374-1.925-1.415-2.167-1.143-1.943-.14.08-.674 7.254-.316.37-.729.28-.607-.461-.322-.747.322-1.476.389-1.924.315-1.53.286-1.9.17-.632-.012-.042-.14.018-1.434 1.967-2.18 2.945-1.726 1.845-.414.164-.717-.37.067-.662.401-.589 2.388-3.036 1.44-1.882.93-1.086-.006-.158h-.055L4.132 18.56l-1.13.146-.487-.456.061-.746.231-.243 1.908-1.312-.006.006z" fill="#D97757" fill-rule="nonzero"/></svg>`),
		gemini: mustSVG(`<svg viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><path d="M20.616 10.835a14.147 14.147 0 01-4.45-3.001 14.111 14.111 0 01-3.678-6.452.503.503 0 00-.975 0 14.134 14.134 0 01-3.679 6.452 14.155 14.155 0 01-4.45 3.001c-.65.28-1.318.505-2.002.678a.502.502 0 000 .975c.684.172 1.35.397 2.002.677a14.147 14.147 0 014.45 3.001 14.112 14.112 0 013.679 6.453.502.502 0 00.975 0c.172-.685.397-1.351.677-2.003a14.145 14.145 0 013.001-4.45 14.113 14.113 0 016.453-3.678.503.503 0 000-.975 13.245 13.245 0 01-2.003-.678z" fill="#3186FF"/><path d="M20.616 10.835a14.147 14.147 0 01-4.45-3.001 14.111 14.111 0 01-3.678-6.452.503.503 0 00-.975 0 14.134 14.134 0 01-3.679 6.452 14.155 14.155 0 01-4.45 3.001c-.65.28-1.318.505-2.002.678a.502.502 0 000 .975c.684.172 1.35.397 2.002.677a14.147 14.147 0 014.45 3.001 14.112 14.112 0 013.679 6.453.502.502 0 00.975 0c.172-.685.397-1.351.677-2.003a14.145 14.145 0 013.001-4.45 14.113 14.113 0 016.453-3.678.503.503 0 000-.975 13.245 13.245 0 01-2.003-.678z" fill="url(#gem-g0)"/><path d="M20.616 10.835a14.147 14.147 0 01-4.45-3.001 14.111 14.111 0 01-3.678-6.452.503.503 0 00-.975 0 14.134 14.134 0 01-3.679 6.452 14.155 14.155 0 01-4.45 3.001c-.65.28-1.318.505-2.002.678a.502.502 0 000 .975c.684.172 1.35.397 2.002.677a14.147 14.147 0 014.45 3.001 14.112 14.112 0 013.679 6.453.502.502 0 00.975 0c.172-.685.397-1.351.677-2.003a14.145 14.145 0 013.001-4.45 14.113 14.113 0 016.453-3.678.503.503 0 000-.975 13.245 13.245 0 01-2.003-.678z" fill="url(#gem-g1)"/><path d="M20.616 10.835a14.147 14.147 0 01-4.45-3.001 14.111 14.111 0 01-3.678-6.452.503.503 0 00-.975 0 14.134 14.134 0 01-3.679 6.452 14.155 14.155 0 01-4.45 3.001c-.65.28-1.318.505-2.002.678a.502.502 0 000 .975c.684.172 1.35.397 2.002.677a14.147 14.147 0 014.45 3.001 14.112 14.112 0 013.679 6.453.502.502 0 00.975 0c.172-.685.397-1.351.677-2.003a14.145 14.145 0 013.001-4.45 14.113 14.113 0 016.453-3.678.503.503 0 000-.975 13.245 13.245 0 01-2.003-.678z" fill="url(#gem-g2)"/><defs><linearGradient gradientUnits="userSpaceOnUse" id="gem-g0" x1="7" x2="11" y1="15.5" y2="12"><stop stop-color="#08B962"/><stop offset="1" stop-color="#08B962" stop-opacity="0"/></linearGradient><linearGradient gradientUnits="userSpaceOnUse" id="gem-g1" x1="8" x2="11.5" y1="5.5" y2="11"><stop stop-color="#F94543"/><stop offset="1" stop-color="#F94543" stop-opacity="0"/></linearGradient><linearGradient gradientUnits="userSpaceOnUse" id="gem-g2" x1="3.5" x2="17.5" y1="13.5" y2="12"><stop stop-color="#FABC12"/><stop offset=".46" stop-color="#FABC12" stop-opacity="0"/></linearGradient></defs></svg>`),
		// Uses the official LobeHub Antigravity arch silhouette with pure SVG radial
		// gradients instead of feGaussianBlur filters (which MyGo's SVG renderer omits).
		antigravity: mustSVG(`<svg viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><path d="M21.751 22.607c1.34 1.005 3.35.335 1.508-1.508C17.73 15.74 18.904 1 12.037 1 5.17 1 6.342 15.74.815 21.1c-2.01 2.009.167 2.511 1.507 1.506 5.192-3.517 4.857-9.714 9.715-9.714 4.857 0 4.522 6.197 9.714 9.715z" fill="#3186FF"/><path d="M21.751 22.607c1.34 1.005 3.35.335 1.508-1.508C17.73 15.74 18.904 1 12.037 1 5.17 1 6.342 15.74.815 21.1c-2.01 2.009.167 2.511 1.507 1.506 5.192-3.517 4.857-9.714 9.715-9.714 4.857 0 4.522 6.197 9.714 9.715z" fill="url(#agy-g0)"/><path d="M21.751 22.607c1.34 1.005 3.35.335 1.508-1.508C17.73 15.74 18.904 1 12.037 1 5.17 1 6.342 15.74.815 21.1c-2.01 2.009.167 2.511 1.507 1.506 5.192-3.517 4.857-9.714 9.715-9.714 4.857 0 4.522 6.197 9.714 9.715z" fill="url(#agy-g1)"/><path d="M21.751 22.607c1.34 1.005 3.35.335 1.508-1.508C17.73 15.74 18.904 1 12.037 1 5.17 1 6.342 15.74.815 21.1c-2.01 2.009.167 2.511 1.507 1.506 5.192-3.517 4.857-9.714 9.715-9.714 4.857 0 4.522 6.197 9.714 9.715z" fill="url(#agy-g2)"/><defs><radialGradient gradientUnits="userSpaceOnUse" id="agy-g0" cx="15.8" cy="4.2" r="9.5"><stop stop-color="#FC413D"/><stop offset="1" stop-color="#FC413D" stop-opacity="0"/></radialGradient><radialGradient gradientUnits="userSpaceOnUse" id="agy-g1" cx="9.2" cy="3.6" r="8.2"><stop stop-color="#FBBC04"/><stop offset="1" stop-color="#FBBC04" stop-opacity="0"/></radialGradient><radialGradient gradientUnits="userSpaceOnUse" id="agy-g2" cx="4.8" cy="11.4" r="9.2"><stop stop-color="#00B95C"/><stop offset="1" stop-color="#00B95C" stop-opacity="0"/></radialGradient></defs></svg>`),
		github:      mustSVG(`<svg viewBox="0 0 24 24" fill="currentColor" xmlns="http://www.w3.org/2000/svg"><path d="M12 .297c-6.63 0-12 5.373-12 12 0 5.303 3.438 9.8 8.205 11.385.6.113.82-.258.82-.577 0-.285-.01-1.04-.015-2.04-3.338.724-4.042-1.61-4.042-1.61C4.422 18.07 3.633 17.7 3.633 17.7c-1.087-.744.084-.729.084-.729 1.205.084 1.838 1.236 1.838 1.236 1.07 1.835 2.809 1.305 3.495.998.108-.776.417-1.305.76-1.605-2.665-.3-5.466-1.332-5.466-5.93 0-1.31.465-2.38 1.235-3.22-.135-.303-.54-1.523.105-3.176 0 0 1.005-.322 3.3 1.23.96-.267 1.98-.399 3-.405 1.02.006 2.04.138 3 .405 2.28-1.552 3.285-1.23 3.285-1.23.645 1.653.24 2.873.12 3.176.765.84 1.23 1.91 1.23 3.22 0 4.61-2.805 5.625-5.475 5.92.42.36.81 1.096.81 2.22 0 1.606-.015 2.896-.015 3.286 0 .315.21.69.825.57C20.565 22.092 24 17.592 24 12.297c0-6.627-5.373-12-12-12"/></svg>`),
		gitlab:      mustSVG(`<svg viewBox="0 0 24 24" fill="currentColor" xmlns="http://www.w3.org/2000/svg"><path d="M23.955 13.587l-1.342-4.135-2.664-8.189a.455.455 0 0 0-.867 0L16.418 9.45H7.582L4.918 1.263a.455.455 0 0 0-.867 0L1.386 9.45.044 13.587a.924.924 0 0 0 .331 1.023L12 23.054l11.625-8.443a.92.92 0 0 0 .33-1.024"/></svg>`),
	}
}

// Lucide SVGs from lucide-static v1.91.0 (https://lucide.dev), see lucide/LICENSE.
//
//go:embed brands/*.svg lucide/*.svg lucide/LICENSE
var iconAssets embed.FS

var providerIcons = map[Provider]*ui.SVG{
	ProviderClaude:      icons.claude,
	ProviderCodex:       loadSVG("brands/codex"),
	ProviderAntigravity: icons.antigravity,
	ProviderOpenCode:    loadSVG("brands/opencode"),
	ProviderHermes:      loadSVG("brands/hermesagent"),
	ProviderZCode:       loadSVG("brands/zcode"),
	ProviderPi:          loadSVG("brands/pi"),
	ProviderGrok:        loadSVG("brands/grok"),
	ProviderMiMoCode:    loadSVG("brands/xiaomimimo"),
	ProviderKimi:        loadSVG("brands/kimi-color"),
	ProviderDSH:         loadSVG("brands/dsh"),
	ProviderDroid:       loadSVG("brands/droid"),
	ProviderOhMyPi:      loadSVG("brands/ohmypi"),
	ProviderCodeBuddy:   loadSVG("brands/codebuddy-color"),
	ProviderCursor:      loadSVG("brands/cursor"),
	ProviderCopilot:     loadSVG("brands/githubcopilot"),
	ProviderQwen:        loadSVG("brands/qwen"),
	ProviderKiro:        loadSVG("brands/kiro"),
	ProviderCline:       loadSVG("brands/cline"),
}

func loadSVG(name string) *ui.SVG {
	data, err := iconAssets.ReadFile(name + ".svg")
	if err != nil {
		panic(err)
	}
	return ui.MustParseSVG(data)
}

func providerIcon(p Provider) *ui.SVG {
	if icon := providerIcons[p]; icon != nil {
		return icon
	}
	return icons.claude
}

func providerColor(p Provider, pal components.Palette) style.Color {
	switch p {
	case ProviderAntigravity:
		return pal.GeminiBrand
	case ProviderClaude:
		return pal.ClaudeBrand
	default:
		return pal.Text
	}
}

func modelIconAndColor(iconKind string, pal components.Palette) (*ui.SVG, style.Color) {
	if iconKind == "gemini" {
		return icons.gemini, pal.GeminiBrand
	}
	p := Provider(iconKind)
	if icon := providerIcons[p]; icon != nil {
		return icon, providerColor(p, pal)
	}
	return icons.antigravity, pal.GeminiBrand
}

// renderBrandIcon draws a vendor or model logo SVG in its native brand colors
// and gradients via ui.Image. Monochrome marks using currentColor
// inherit fallbackColor so they stay crisp in both Light and Dark themes.
func renderBrandIcon(icon *ui.SVG, size float32, fallbackColor style.Color) {
	if icon == nil {
		return
	}
	ui.Image(icon).Style(style.Width(size), style.Height(size), style.TextColor(fallbackColor), style.NoShrink(true))
}

func renderProviderIcon(p Provider, size float32, pal components.Palette) {
	renderBrandIcon(providerIcon(p), size, providerColor(p, pal))
}

// brandGhostButton mirrors components.GhostButton for model selector triggers
// while rendering the leading provider mark in full native SVG colors.
func brandGhostButton(pal components.Palette, label string, p Provider, active bool) ui.Element {
	fg := pal.TextSecondary
	attrs := []style.Attr{
		style.Padding(5, 9),
		style.Radius(components.RadiusControl),
		style.Gap(6),
		style.Align(style.Center),
		style.Cursor(style.CursorPointer),
		components.HoverTransition,
	}
	if active {
		fg = pal.Text
		attrs = append(attrs, style.Background(pal.SurfaceActive), style.TextColor(fg))
	} else {
		attrs = append(attrs, style.TextColor(fg), style.Hover(style.Background(pal.SurfaceHover), style.TextColor(pal.Text)))
	}
	btn := ui.ButtonBase().Label(label).Style(attrs...)
	btn.Children(func() {
		renderProviderIcon(p, 13, pal)
		if label != "" {
			w := components.WeightRegular
			if active {
				w = components.WeightMedium
			}
			ui.Text(label).Style(style.FontSize(12), style.FontWeight(w), style.SingleLine(true), style.MinWidth(0))
		}
	})
	return btn
}
