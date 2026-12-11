package coveui

import (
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
	terminal     *ui.SVG
	check        *ui.SVG
	hand         *ui.SVG
	chevronD     *ui.SVG
	chevronL     *ui.SVG
	chevronR     *ui.SVG
	file         *ui.SVG
	fileCode     *ui.SVG
	paperclip    *ui.SVG
	edit         *ui.SVG
	send         *ui.SVG
	closeX       *ui.SVG
	sun          *ui.SVG
	moon         *ui.SVG
	claude       *ui.SVG
	codex        *ui.SVG
	gemini       *ui.SVG
	antigravity  *ui.SVG
	opencode     *ui.SVG
	hermes       *ui.SVG
	zcode        *ui.SVG
	pi           *ui.SVG
	kimi         *ui.SVG
	dsh          *ui.SVG
	droid        *ui.SVG
	external     *ui.SVG
	split        *ui.SVG
	chatIcon     *ui.SVG
	pin          *ui.SVG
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
	refresh      *ui.SVG
	gauge        *ui.SVG
	shield       *ui.SVG
	info         *ui.SVG
	stopSquare   *ui.SVG
	trash        *ui.SVG
	panelLeft    *ui.SVG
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
	qrCode       *ui.SVG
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
		ellipsis: mustSVG(`<svg viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg" fill="currentColor"><circle cx="5" cy="12" r="1.8"/><circle cx="12" cy="12" r="1.8"/><circle cx="19" cy="12" r="1.8"/></svg>`),
		// Cove "Worktree Fork" app emblem (Concept D): base commit node branching
		// into 3 parallel multi-agent worktree lanes forming a subtle C-inlet.
		// Shared userSpaceOnUse gradients keep rail-to-orb transitions seamless.
		logo:      mustSVG(`<svg viewBox="0 0 64 64" xmlns="http://www.w3.org/2000/svg"><defs><linearGradient id="cove-bg" x1="8" y1="2" x2="56" y2="62" gradientUnits="userSpaceOnUse"><stop offset="0" stop-color="#1E222D"/><stop offset="0.55" stop-color="#11131A"/><stop offset="1" stop-color="#090A0F"/></linearGradient><linearGradient id="cove-rim" x1="32" y1="2" x2="32" y2="62" gradientUnits="userSpaceOnUse"><stop offset="0" stop-color="#FFFFFF" stop-opacity="0.24"/><stop offset="0.4" stop-color="#FFFFFF" stop-opacity="0.06"/><stop offset="1" stop-color="#FFFFFF" stop-opacity="0.02"/></linearGradient><radialGradient id="cove-glow" cx="44" cy="18" r="34" gradientUnits="userSpaceOnUse"><stop offset="0" stop-color="#38BDF8" stop-opacity="0.20"/><stop offset="1" stop-color="#38BDF8" stop-opacity="0"/></radialGradient><linearGradient id="cove-top" x1="18" y1="32" x2="48.5" y2="18" gradientUnits="userSpaceOnUse"><stop offset="0" stop-color="#FFFFFF"/><stop offset="0.24" stop-color="#FFFFFF"/><stop offset="0.65" stop-color="#67D4FA"/><stop offset="1" stop-color="#29B6F6"/></linearGradient><linearGradient id="cove-bot" x1="18" y1="32" x2="48.5" y2="46" gradientUnits="userSpaceOnUse"><stop offset="0" stop-color="#FFFFFF"/><stop offset="0.24" stop-color="#FFFFFF"/><stop offset="0.65" stop-color="#C4B5FD"/><stop offset="1" stop-color="#9B7AF5"/></linearGradient><linearGradient id="cove-mid" x1="27.5" y1="32" x2="50" y2="32" gradientUnits="userSpaceOnUse"><stop offset="0" stop-color="#38BDF8"/><stop offset="0.55" stop-color="#2DD4BF"/><stop offset="1" stop-color="#34D399"/></linearGradient></defs><rect x="2" y="2" width="60" height="60" rx="15" fill="url(#cove-bg)"/><rect x="2" y="2" width="60" height="60" rx="15" fill="url(#cove-glow)"/><rect x="2.6" y="2.6" width="58.8" height="58.8" rx="14.4" fill="none" stroke="url(#cove-rim)" stroke-width="1.2"/><path d="M18 32C18 22.5 23.5 18 33 18H45" fill="none" stroke="url(#cove-top)" stroke-width="4.4" stroke-linecap="round"/><circle cx="45" cy="18" r="3.5" fill="url(#cove-top)"/><path d="M18 32C18 41.5 23.5 46 33 46H45" fill="none" stroke="url(#cove-bot)" stroke-width="4.4" stroke-linecap="round"/><circle cx="45" cy="46" r="3.5" fill="url(#cove-bot)"/><path d="M29.5 32H46.5" fill="none" stroke="url(#cove-mid)" stroke-width="4.4" stroke-linecap="round"/><circle cx="46.5" cy="32" r="3.5" fill="url(#cove-mid)"/><circle cx="18" cy="32" r="4.6" fill="#FFFFFF"/></svg>`),
		logoMono:  mustSVG(`<svg viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><path d="M6 12C6 7.8 8.6 6 12.6 6H17.5" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round"/><path d="M6 12C6 16.2 8.6 18 12.6 18H17.5" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round"/><path d="M11 12H18" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round"/><circle cx="6" cy="12" r="2.3" fill="currentColor"/><circle cx="18" cy="6" r="1.7" fill="currentColor"/><circle cx="18.5" cy="12" r="1.7" fill="currentColor"/><circle cx="18" cy="18" r="1.7" fill="currentColor"/></svg>`),
		plus:      mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round"><line x1="12" y1="5" x2="12" y2="19"/><line x1="5" y1="12" x2="19" y2="12"/></svg>`),
		minus:     mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round"><line x1="5" y1="12" x2="19" y2="12"/></svg>`),
		search:    mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="11" cy="11" r="8"/><line x1="21" y1="21" x2="16.65" y2="16.65"/></svg>`),
		folder:    mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M22 19a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h5l2 3h9a2 2 0 0 1 2 2z"/></svg>`),
		branch:    mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><line x1="6" y1="3" x2="6" y2="15"/><circle cx="18" cy="6" r="3"/><circle cx="6" cy="18" r="3"/><path d="M18 9a9 9 0 0 1-9 9"/></svg>`),
		terminal:  mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polyline points="4 17 10 11 4 5"/><line x1="12" y1="19" x2="20" y2="19"/></svg>`),
		check:     mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><polyline points="20 6 9 17 4 12"/></svg>`),
		hand:      mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M18 11V6a2 2 0 0 0-4 0v4"/><path d="M14 10V4a2 2 0 0 0-4 0v6"/><path d="M10 10.5V6a2 2 0 0 0-4 0v8"/><path d="M18 8a2 2 0 1 1 4 0v6a8 8 0 0 1-8 8h-2c-2.8 0-4.5-.86-5.99-2.34l-3.6-3.6a2 2 0 0 1 2.83-2.82L7 15"/></svg>`),
		chevronD:  mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polyline points="6 9 12 15 18 9"/></svg>`),
		chevronL:  mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polyline points="15 18 9 12 15 6"/></svg>`),
		chevronR:  mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polyline points="9 18 15 12 9 6"/></svg>`),
		file:      mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z"/><polyline points="14 2 14 8 20 8"/><line x1="8" y1="13" x2="16" y2="13"/><line x1="8" y1="17" x2="13" y2="17"/></svg>`),
		fileCode:  mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z"/><polyline points="14 2 14 8 20 8"/><polyline points="10 13 8 15 10 17"/><polyline points="14 13 16 15 14 17"/></svg>`),
		paperclip: mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="m21.44 11.05-9.19 9.19a6 6 0 0 1-8.49-8.49l8.57-8.57A4 4 0 1 1 18 8.84l-8.59 8.57a2 2 0 0 1-2.83-2.83l8.49-8.48"/></svg>`),
		edit:      mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M12 20h9"/><path d="M16.5 3.5a2.121 2.121 0 1 1 3 3L7 19l-4 1 1-4Z"/></svg>`),
		send:      mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.3" stroke-linecap="round" stroke-linejoin="round"><line x1="12" y1="19" x2="12" y2="5"/><polyline points="5 12 12 5 19 12"/></svg>`),
		closeX:    mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><line x1="18" y1="6" x2="6" y2="18"/><line x1="6" y1="6" x2="18" y2="18"/></svg>`),
		sun:       mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round"><circle cx="12" cy="12" r="4"/><path d="M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M4.93 19.07l1.41-1.41M17.66 6.34l1.41-1.41"/></svg>`),
		moon:      mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M21 12.79A9 9 0 1 1 11.21 3 7 7 0 0 0 21 12.79z"/></svg>`),
		// Official vendor brand marks sourced from LobeHub Icons (@lobehub/icons-static-svg).
		// Rendered with ui.Image via renderBrandIcon so multi-color fills and gradients
		// display natively while currentColor (OpenAI/Codex) still follows Light/Dark theme.
		claude: mustSVG(`<svg viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><path d="M4.709 15.955l4.72-2.647.08-.23-.08-.128H9.2l-.79-.048-2.698-.073-2.339-.097-2.266-.122-.571-.121L0 11.784l.055-.352.48-.321.686.06 1.52.103 2.278.158 1.652.097 2.449.255h.389l.055-.157-.134-.098-.103-.097-2.358-1.596-2.552-1.688-1.336-.972-.724-.491-.364-.462-.158-1.008.656-.722.881.06.225.061.893.686 1.908 1.476 2.491 1.833.365.304.145-.103.019-.073-.164-.274-1.355-2.446-1.446-2.49-.644-1.032-.17-.619a2.97 2.97 0 01-.104-.729L6.283.134 6.696 0l.996.134.42.364.62 1.414 1.002 2.229 1.555 3.03.456.898.243.832.091.255h.158V9.01l.128-1.706.237-2.095.23-2.695.08-.76.376-.91.747-.492.584.28.48.685-.067.444-.286 1.851-.559 2.903-.364 1.942h.212l.243-.242.985-1.306 1.652-2.064.73-.82.85-.904.547-.431h1.033l.76 1.129-.34 1.166-1.064 1.347-.881 1.142-1.264 1.7-.79 1.36.073.11.188-.02 2.856-.606 1.543-.28 1.841-.315.833.388.091.395-.328.807-1.969.486-2.309.462-3.439.813-.042.03.049.061 1.549.146.662.036h1.622l3.02.225.79.522.474.638-.079.485-1.215.62-1.64-.389-3.829-.91-1.312-.329h-.182v.11l1.093 1.068 2.006 1.81 2.509 2.33.127.578-.322.455-.34-.049-2.205-1.657-.851-.747-1.926-1.62h-.128v.17l.444.649 2.345 3.521.122 1.08-.17.353-.608.213-.668-.122-1.374-1.925-1.415-2.167-1.143-1.943-.14.08-.674 7.254-.316.37-.729.28-.607-.461-.322-.747.322-1.476.389-1.924.315-1.53.286-1.9.17-.632-.012-.042-.14.018-1.434 1.967-2.18 2.945-1.726 1.845-.414.164-.717-.37.067-.662.401-.589 2.388-3.036 1.44-1.882.93-1.086-.006-.158h-.055L4.132 18.56l-1.13.146-.487-.456.061-.746.231-.243 1.908-1.312-.006.006z" fill="#D97757" fill-rule="nonzero"/></svg>`),
		codex:  mustSVG(`<svg viewBox="0 0 24 24" fill="currentColor" fill-rule="evenodd" xmlns="http://www.w3.org/2000/svg"><path d="M9.205 8.658v-2.26c0-.19.072-.333.238-.428l4.543-2.616c.619-.357 1.356-.523 2.117-.523 2.854 0 4.662 2.212 4.662 4.566 0 .167 0 .357-.024.547l-4.71-2.759a.797.797 0 00-.856 0l-5.97 3.473zm10.609 8.8V12.06c0-.333-.143-.57-.429-.737l-5.97-3.473 1.95-1.118a.433.433 0 01.476 0l4.543 2.617c1.309.76 2.189 2.378 2.189 3.948 0 1.808-1.07 3.473-2.76 4.163zM7.802 12.703l-1.95-1.142c-.167-.095-.239-.238-.239-.428V5.899c0-2.545 1.95-4.472 4.591-4.472 1 0 1.927.333 2.712.928L8.23 5.067c-.285.166-.428.404-.428.737v6.898zM12 15.128l-2.795-1.57v-3.33L12 8.658l2.795 1.57v3.33L12 15.128zm1.796 7.23c-1 0-1.927-.332-2.712-.927l4.686-2.712c.285-.166.428-.404.428-.737v-6.898l1.974 1.142c.167.095.238.238.238.428v5.233c0 2.545-1.974 4.472-4.614 4.472zm-5.637-5.303l-4.544-2.617c-1.308-.761-2.188-2.378-2.188-3.948A4.482 4.482 0 014.21 6.327v5.423c0 .333.143.571.428.738l5.947 3.449-1.95 1.118a.432.432 0 01-.476 0zm-.262 3.9c-2.688 0-4.662-2.021-4.662-4.519 0-.19.024-.38.047-.57l4.686 2.71c.286.167.571.167.856 0l5.97-3.448v2.26c0 .19-.07.333-.237.428l-4.543 2.616c-.619.357-1.356.523-2.117.523zm5.899 2.83a5.947 5.947 0 005.827-4.756C22.287 18.339 24 15.84 24 13.296c0-1.665-.713-3.282-1.998-4.448.119-.5.19-.999.19-1.498 0-3.401-2.759-5.947-5.946-5.947-.642 0-1.26.095-1.88.31A5.962 5.962 0 0010.205 0a5.947 5.947 0 00-5.827 4.757C1.713 5.447 0 7.945 0 10.49c0 1.666.713 3.283 1.998 4.448-.119.5-.19 1-.19 1.499 0 3.401 2.759 5.946 5.946 5.946.642 0 1.26-.095 1.88-.309a5.96 5.96 0 004.162 1.713z"/></svg>`),
		gemini: mustSVG(`<svg viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><path d="M20.616 10.835a14.147 14.147 0 01-4.45-3.001 14.111 14.111 0 01-3.678-6.452.503.503 0 00-.975 0 14.134 14.134 0 01-3.679 6.452 14.155 14.155 0 01-4.45 3.001c-.65.28-1.318.505-2.002.678a.502.502 0 000 .975c.684.172 1.35.397 2.002.677a14.147 14.147 0 014.45 3.001 14.112 14.112 0 013.679 6.453.502.502 0 00.975 0c.172-.685.397-1.351.677-2.003a14.145 14.145 0 013.001-4.45 14.113 14.113 0 016.453-3.678.503.503 0 000-.975 13.245 13.245 0 01-2.003-.678z" fill="#3186FF"/><path d="M20.616 10.835a14.147 14.147 0 01-4.45-3.001 14.111 14.111 0 01-3.678-6.452.503.503 0 00-.975 0 14.134 14.134 0 01-3.679 6.452 14.155 14.155 0 01-4.45 3.001c-.65.28-1.318.505-2.002.678a.502.502 0 000 .975c.684.172 1.35.397 2.002.677a14.147 14.147 0 014.45 3.001 14.112 14.112 0 013.679 6.453.502.502 0 00.975 0c.172-.685.397-1.351.677-2.003a14.145 14.145 0 013.001-4.45 14.113 14.113 0 016.453-3.678.503.503 0 000-.975 13.245 13.245 0 01-2.003-.678z" fill="url(#gem-g0)"/><path d="M20.616 10.835a14.147 14.147 0 01-4.45-3.001 14.111 14.111 0 01-3.678-6.452.503.503 0 00-.975 0 14.134 14.134 0 01-3.679 6.452 14.155 14.155 0 01-4.45 3.001c-.65.28-1.318.505-2.002.678a.502.502 0 000 .975c.684.172 1.35.397 2.002.677a14.147 14.147 0 014.45 3.001 14.112 14.112 0 013.679 6.453.502.502 0 00.975 0c.172-.685.397-1.351.677-2.003a14.145 14.145 0 013.001-4.45 14.113 14.113 0 016.453-3.678.503.503 0 000-.975 13.245 13.245 0 01-2.003-.678z" fill="url(#gem-g1)"/><path d="M20.616 10.835a14.147 14.147 0 01-4.45-3.001 14.111 14.111 0 01-3.678-6.452.503.503 0 00-.975 0 14.134 14.134 0 01-3.679 6.452 14.155 14.155 0 01-4.45 3.001c-.65.28-1.318.505-2.002.678a.502.502 0 000 .975c.684.172 1.35.397 2.002.677a14.147 14.147 0 014.45 3.001 14.112 14.112 0 013.679 6.453.502.502 0 00.975 0c.172-.685.397-1.351.677-2.003a14.145 14.145 0 013.001-4.45 14.113 14.113 0 016.453-3.678.503.503 0 000-.975 13.245 13.245 0 01-2.003-.678z" fill="url(#gem-g2)"/><defs><linearGradient gradientUnits="userSpaceOnUse" id="gem-g0" x1="7" x2="11" y1="15.5" y2="12"><stop stop-color="#08B962"/><stop offset="1" stop-color="#08B962" stop-opacity="0"/></linearGradient><linearGradient gradientUnits="userSpaceOnUse" id="gem-g1" x1="8" x2="11.5" y1="5.5" y2="11"><stop stop-color="#F94543"/><stop offset="1" stop-color="#F94543" stop-opacity="0"/></linearGradient><linearGradient gradientUnits="userSpaceOnUse" id="gem-g2" x1="3.5" x2="17.5" y1="13.5" y2="12"><stop stop-color="#FABC12"/><stop offset=".46" stop-color="#FABC12" stop-opacity="0"/></linearGradient></defs></svg>`),
		// Uses the official LobeHub Antigravity arch silhouette with pure SVG radial
		// gradients instead of feGaussianBlur filters (which MyGo's SVG renderer omits).
		antigravity: mustSVG(`<svg viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><path d="M21.751 22.607c1.34 1.005 3.35.335 1.508-1.508C17.73 15.74 18.904 1 12.037 1 5.17 1 6.342 15.74.815 21.1c-2.01 2.009.167 2.511 1.507 1.506 5.192-3.517 4.857-9.714 9.715-9.714 4.857 0 4.522 6.197 9.714 9.715z" fill="#3186FF"/><path d="M21.751 22.607c1.34 1.005 3.35.335 1.508-1.508C17.73 15.74 18.904 1 12.037 1 5.17 1 6.342 15.74.815 21.1c-2.01 2.009.167 2.511 1.507 1.506 5.192-3.517 4.857-9.714 9.715-9.714 4.857 0 4.522 6.197 9.714 9.715z" fill="url(#agy-g0)"/><path d="M21.751 22.607c1.34 1.005 3.35.335 1.508-1.508C17.73 15.74 18.904 1 12.037 1 5.17 1 6.342 15.74.815 21.1c-2.01 2.009.167 2.511 1.507 1.506 5.192-3.517 4.857-9.714 9.715-9.714 4.857 0 4.522 6.197 9.714 9.715z" fill="url(#agy-g1)"/><path d="M21.751 22.607c1.34 1.005 3.35.335 1.508-1.508C17.73 15.74 18.904 1 12.037 1 5.17 1 6.342 15.74.815 21.1c-2.01 2.009.167 2.511 1.507 1.506 5.192-3.517 4.857-9.714 9.715-9.714 4.857 0 4.522 6.197 9.714 9.715z" fill="url(#agy-g2)"/><defs><radialGradient gradientUnits="userSpaceOnUse" id="agy-g0" cx="15.8" cy="4.2" r="9.5"><stop stop-color="#FC413D"/><stop offset="1" stop-color="#FC413D" stop-opacity="0"/></radialGradient><radialGradient gradientUnits="userSpaceOnUse" id="agy-g1" cx="9.2" cy="3.6" r="8.2"><stop stop-color="#FBBC04"/><stop offset="1" stop-color="#FBBC04" stop-opacity="0"/></radialGradient><radialGradient gradientUnits="userSpaceOnUse" id="agy-g2" cx="4.8" cy="11.4" r="9.2"><stop stop-color="#00B95C"/><stop offset="1" stop-color="#00B95C" stop-opacity="0"/></radialGradient></defs></svg>`),
		// OpenCode's geometric square-cornered "O" mark with muted lower counter block.
		// Uses currentColor so it stays crisp in both Light and Dark themes.
		opencode: mustSVG(`<svg viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><path d="M4 2.5h16v19H4v-19zm3.5 3.5v12h9V6h-9z" fill="currentColor" fill-rule="evenodd"/><rect x="7.5" y="13" width="9" height="5" fill="currentColor" fill-opacity="0.35"/></svg>`),
		pi:       mustSVG(`<svg viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><path fill="currentColor" d="M3 3h13.5v9H12V7.5H3zm0 4.5h4.5V12H12v4.5H7.5V21H3zM16.5 12H21v9h-4.5z"/></svg>`),
		// Hermes winged caduceus emblem in monochrome currentColor for crisp Light/Dark rendering.
		hermes: mustSVG(`<svg viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><circle cx="12" cy="4.5" r="2" fill="currentColor"/><line x1="12" y1="6.5" x2="12" y2="21" stroke="currentColor" stroke-width="2" stroke-linecap="round"/><path d="M10 7.2C7.4 5 4.2 4.8 1.8 6.5c1.8.8 3.2 2 3.8 3.6 1.5-.7 3-.7 4.4-.2V7.2z" fill="currentColor"/><path d="M14 7.2c2.6-2.2 5.8-2.4 8.2-.7-1.8.8-3.2 2-3.8 3.6-1.5-.7-3-.7-4.4-.2V7.2z" fill="currentColor"/><path d="M8.2 12.2c0 2.2 7.6 2.2 7.6 4.6 0 1.4-1.7 2.2-3.8 2.5" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round"/><path d="M15.8 12.2c0 2.2-7.6 2.2-7.6 4.6 0 1.4 1.7 2.2 3.8 2.5" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round"/></svg>`),
		// ZCode geometric "Z" emblem in monochrome currentColor for crisp Light/Dark rendering.
		zcode: mustSVG(`<svg viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><path d="M4.5 5h15v3.2L9.8 15.8h9.7V19h-15v-3.2L14.2 8.2H4.5V5z" fill="currentColor"/><rect x="4.5" y="10.8" width="4.2" height="2.4" rx="1" fill="currentColor" fill-opacity="0.38"/><rect x="15.3" y="10.8" width="4.2" height="2.4" rx="1" fill="currentColor" fill-opacity="0.38"/></svg>`),
		// Kimi geometric "K" with moon-dot accent in monochrome currentColor.
		kimi: mustSVG(`<svg viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><path d="M5 4h3.2v7.2L14.8 4H19l-6.6 7.4L19.4 20h-4.3l-5.3-6.6-1.6 1.8V20H5V4z" fill="currentColor"/><circle cx="18.2" cy="5.8" r="2.1" fill="currentColor" fill-opacity="0.45"/></svg>`),
		// DeepSeek Harness geometric stylized whale/D emblem in monochrome currentColor.
		dsh: mustSVG(`<svg viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><path d="M4.5 5h7.2c4.4 0 7.8 3 7.8 7s-3.4 7-7.8 7H4.5V5zm3.3 3.1v7.8h3.7c2.6 0 4.5-1.6 4.5-3.9s-1.9-3.9-4.5-3.9H7.8z" fill="currentColor"/><path d="M10.2 10.6h2.8a1.4 1.4 0 0 1 0 2.8h-2.8v-2.8z" fill="currentColor" fill-opacity="0.42"/></svg>`),
		// Factory Droid geometric visor & antenna emblem in monochrome currentColor.
		droid:        mustSVG(`<svg viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg"><path d="M12 2.5a1.5 1.5 0 0 1 1.5 1.5v2h4a3.5 3.5 0 0 1 3.5 3.5v7A3.5 3.5 0 0 1 17.5 20h-11A3.5 3.5 0 0 1 3 16.5v-7A3.5 3.5 0 0 1 6.5 6h4V4A1.5 1.5 0 0 1 12 2.5zm-5.5 6a1.5 1.5 0 0 0-1.5 1.5v6a1.5 1.5 0 0 0 1.5 1.5h11a1.5 1.5 0 0 0 1.5-1.5v-6a1.5 1.5 0 0 0-1.5-1.5h-11z" fill="currentColor"/><rect x="7" y="10.8" width="10" height="4.4" rx="2.2" fill="currentColor" fill-opacity="0.28"/><circle cx="9.6" cy="13" r="1.3" fill="currentColor"/><circle cx="14.4" cy="13" r="1.3" fill="currentColor"/></svg>`),
		external:     mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6"/><polyline points="15 3 21 3 21 9"/><line x1="10" y1="14" x2="21" y2="3"/></svg>`),
		split:        mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="4" width="18" height="16" rx="2.5"/><line x1="12" y1="4" x2="12" y2="20"/></svg>`),
		chatIcon:     mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z"/></svg>`),
		pin:          mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M12 17v5"/><path d="M9 10.76a2 2 0 0 1-1.11 1.79l-1.78.9A2 2 0 0 0 5 15.24V16a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1v-.76a2 2 0 0 0-1.11-1.79l-1.78-.9A2 2 0 0 1 15 10.76V7a1 1 0 0 1 1-1 2 2 0 0 0 0-4H8a2 2 0 0 0 0 4 1 1 0 0 1 1 1z"/></svg>`),
		copyIcon:     mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="9" y="9" width="11" height="11" rx="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/></svg>`),
		closeOthers:  mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="8" y="8" width="13" height="13" rx="2.5"/><path d="M5 16H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2v1"/><path d="m12 12 5 5M17 12l-5 5"/></svg>`),
		arrowRight:   mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><line x1="5" y1="12" x2="19" y2="12"/><polyline points="13 6 19 12 13 18"/></svg>`),
		arrowLeft:    mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><line x1="19" y1="12" x2="5" y2="12"/><polyline points="11 6 5 12 11 18"/></svg>`),
		arrowDown:    mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><line x1="12" y1="5" x2="12" y2="19"/><polyline points="6 13 12 19 18 13"/></svg>`),
		arrowUp:      mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><line x1="12" y1="19" x2="12" y2="5"/><polyline points="6 11 12 5 18 11"/></svg>`),
		noColor:      mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round"><circle cx="12" cy="12" r="9"/><line x1="5.6" y1="5.6" x2="18.4" y2="18.4"/></svg>`),
		settings:     mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09a1.65 1.65 0 0 0-1-1.51 1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09a1.65 1.65 0 0 0 1.51-1 1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33h.01a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82v.01a1.65 1.65 0 0 0 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z"/></svg>`),
		sliders:      mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><line x1="4" y1="21" x2="4" y2="14"/><line x1="4" y1="10" x2="4" y2="3"/><line x1="12" y1="21" x2="12" y2="12"/><line x1="12" y1="8" x2="12" y2="3"/><line x1="20" y1="21" x2="20" y2="16"/><line x1="20" y1="12" x2="20" y2="3"/><line x1="1" y1="14" x2="7" y2="14"/><line x1="9" y1="8" x2="15" y2="8"/><line x1="17" y1="16" x2="23" y2="16"/></svg>`),
		paletteIcon:  mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="13.5" cy="6.5" r=".8" fill="currentColor"/><circle cx="17.5" cy="10.5" r=".8" fill="currentColor"/><circle cx="8.5" cy="7.5" r=".8" fill="currentColor"/><circle cx="6.5" cy="12.5" r=".8" fill="currentColor"/><path d="M12 2C6.5 2 2 6.5 2 12s4.5 10 10 10c.926 0 1.648-.746 1.648-1.688 0-.437-.18-.835-.437-1.125-.29-.289-.438-.652-.438-1.125a1.64 1.64 0 0 1 1.668-1.668h1.996c3.051 0 5.555-2.503 5.555-5.554C21.965 6.012 17.461 2 12 2z"/></svg>`),
		bell:         mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M18 8A6 6 0 0 0 6 8c0 7-3 9-3 9h18s-3-2-3-9"/><path d="M13.73 21a2 2 0 0 1-3.46 0"/></svg>`),
		refresh:      mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><polyline points="23 4 23 10 17 10"/><path d="M20.49 15a9 9 0 1 1-2.12-9.36L23 10"/></svg>`),
		gauge:        mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M5 18a9 9 0 1 1 14 0H5z"/><path d="m12 14 4-4"/></svg>`),
		shield:       mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z"/></svg>`),
		info:         mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="9.5"/><line x1="12" y1="16" x2="12" y2="11.5"/><circle cx="12" cy="8" r=".7" fill="currentColor"/></svg>`),
		stopSquare:   mustSVG(`<svg viewBox="0 0 24 24" fill="currentColor"><rect x="6" y="6" width="12" height="12" rx="2.5"/></svg>`),
		trash:        mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><polyline points="3 6 5 6 21 6"/><path d="M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6"/><path d="M10 11v6M14 11v6"/><path d="M9 6V4a1 1 0 0 1 1-1h4a1 1 0 0 1 1 1v2"/></svg>`),
		panelLeft:    mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="4" width="18" height="16" rx="2.5"/><line x1="9" y1="4" x2="9" y2="20"/></svg>`),
		wrench:       mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M14.7 6.3a1 1 0 0 0 0 1.4l1.6 1.6a1 1 0 0 0 1.4 0l3.77-3.77a6 6 0 0 1-7.94 7.94l-6.91 6.91a2.12 2.12 0 0 1-3-3l6.91-6.91a6 6 0 0 1 7.94-7.94l-3.76 3.76z"/></svg>`),
		brain:        mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><path d="M12 5a3 3 0 1 0-5.997.125 4 4 0 0 0-2.526 5.77 4 4 0 0 0 .556 6.588A4 4 0 1 0 12 18Z"/><path d="M12 5a3 3 0 1 1 5.997.125 4 4 0 0 1 2.526 5.77 4 4 0 0 1-.556 6.588A4 4 0 1 1 12 18Z"/><path d="M15 13a4.5 4.5 0 0 1-3-4 4.5 4.5 0 0 1-3 4"/><path d="M12 18v-5"/></svg>`),
		listChecks:   mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="m3 7 2 2 4-4"/><path d="m3 17 2 2 4-4"/><path d="M13 6h8"/><path d="M13 12h8"/><path d="M13 18h8"/></svg>`),
		pullRequest:  mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><circle cx="18" cy="18" r="3"/><circle cx="6" cy="6" r="3"/><path d="M13 6h3a2 2 0 0 1 2 2v7"/><line x1="6" y1="9" x2="6" y2="21"/></svg>`),
		github:       mustSVG(`<svg viewBox="0 0 24 24" fill="currentColor" xmlns="http://www.w3.org/2000/svg"><path d="M12 .297c-6.63 0-12 5.373-12 12 0 5.303 3.438 9.8 8.205 11.385.6.113.82-.258.82-.577 0-.285-.01-1.04-.015-2.04-3.338.724-4.042-1.61-4.042-1.61C4.422 18.07 3.633 17.7 3.633 17.7c-1.087-.744.084-.729.084-.729 1.205.084 1.838 1.236 1.838 1.236 1.07 1.835 2.809 1.305 3.495.998.108-.776.417-1.305.76-1.605-2.665-.3-5.466-1.332-5.466-5.93 0-1.31.465-2.38 1.235-3.22-.135-.303-.54-1.523.105-3.176 0 0 1.005-.322 3.3 1.23.96-.267 1.98-.399 3-.405 1.02.006 2.04.138 3 .405 2.28-1.552 3.285-1.23 3.285-1.23.645 1.653.24 2.873.12 3.176.765.84 1.23 1.91 1.23 3.22 0 4.61-2.805 5.625-5.475 5.92.42.36.81 1.096.81 2.22 0 1.606-.015 2.896-.015 3.286 0 .315.21.69.825.57C20.565 22.092 24 17.592 24 12.297c0-6.627-5.373-12-12-12"/></svg>`),
		gitlab:       mustSVG(`<svg viewBox="0 0 24 24" fill="currentColor" xmlns="http://www.w3.org/2000/svg"><path d="M23.955 13.587l-1.342-4.135-2.664-8.189a.455.455 0 0 0-.867 0L16.418 9.45H7.582L4.918 1.263a.455.455 0 0 0-.867 0L1.386 9.45.044 13.587a.924.924 0 0 0 .331 1.023L12 23.054l11.625-8.443a.92.92 0 0 0 .33-1.024"/></svg>`),
		alertCircle:  mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="9.5"/><line x1="12" y1="8" x2="12" y2="12.5"/><circle cx="12" cy="16" r=".7" fill="currentColor"/></svg>`),
		sparkles:     mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="m12 3-1.9 5.8a2 2 0 0 1-1.3 1.3L3 12l5.8 1.9a2 2 0 0 1 1.3 1.3L12 21l1.9-5.8a2 2 0 0 1 1.3-1.3L21 12l-5.8-1.9a2 2 0 0 1-1.3-1.3Z"/></svg>`),
		eyeOff:       mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M9.88 9.88a3 3 0 1 0 4.24 4.24"/><path d="M10.73 5.08A10.43 10.43 0 0 1 12 5c7 0 10 7 10 7a13.16 13.16 0 0 1-1.67 2.68"/><path d="M6.61 6.61A13.526 13.526 0 0 0 2 12s3 7 10 7a9.74 9.74 0 0 0 5.39-1.61"/><line x1="2" y1="2" x2="22" y2="22"/></svg>`),
		gripVertical: mustSVG(`<svg viewBox="0 0 24 24" fill="currentColor"><circle cx="9" cy="6" r="1.5"/><circle cx="9" cy="12" r="1.5"/><circle cx="9" cy="18" r="1.5"/><circle cx="15" cy="6" r="1.5"/><circle cx="15" cy="12" r="1.5"/><circle cx="15" cy="18" r="1.5"/></svg>`),
		globe:        mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="9.5"/><line x1="2.5" y1="12" x2="21.5" y2="12"/><path d="M12 2.5a14.5 14.5 0 0 1 0 19 14.5 14.5 0 0 1 0-19"/></svg>`),
		qrCode:       mustSVG(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="3" width="7" height="7" rx="1"/><rect x="14" y="3" width="7" height="7" rx="1"/><rect x="3" y="14" width="7" height="7" rx="1"/><path d="M14 14h3v3h-3z"/><path d="M21 14h-1"/><path d="M21 21h-4v-1"/><path d="M14 21v-1"/></svg>`),
	}
}

func providerIcon(p Provider) *ui.SVG {
	switch p {
	case ProviderCodex:
		return icons.codex
	case ProviderAntigravity:
		return icons.antigravity
	case ProviderOpenCode:
		return icons.opencode
	case ProviderHermes:
		return icons.hermes
	case ProviderZCode:
		return icons.zcode
	case ProviderPi:
		return icons.pi
	case ProviderGrok, ProviderMiMoCode, ProviderOhMyPi, ProviderCodeBuddy:
		return icons.terminal
	case ProviderKimi:
		return icons.kimi
	case ProviderDSH:
		return icons.dsh
	case ProviderDroid:
		return icons.droid
	default:
		return icons.claude
	}
}

func providerColor(p Provider, pal components.Palette) style.Color {
	switch p {
	case ProviderCodex, ProviderOpenCode, ProviderHermes, ProviderZCode, ProviderPi, ProviderGrok, ProviderMiMoCode, ProviderKimi, ProviderDSH, ProviderDroid, ProviderOhMyPi, ProviderCodeBuddy:
		return pal.Text
	case ProviderAntigravity:
		return pal.GeminiBrand
	default:
		return pal.ClaudeBrand
	}
}

func modelIconAndColor(iconKind string, pal components.Palette) (*ui.SVG, style.Color) {
	switch iconKind {
	case "gemini":
		return icons.gemini, pal.GeminiBrand
	case "claude":
		return icons.claude, pal.ClaudeBrand
	case "codex":
		return icons.codex, pal.Text
	case "opencode":
		return icons.opencode, pal.Text
	case "hermes":
		return icons.hermes, pal.Text
	case "zcode":
		return icons.zcode, pal.Text
	case "pi":
		return icons.pi, pal.Text
	case "grok":
		return providerIcon(ProviderGrok), providerColor(ProviderGrok, pal)
	case "mimocode":
		return providerIcon(ProviderMiMoCode), providerColor(ProviderMiMoCode, pal)
	case "ohmypi", "codebuddy":
		return icons.terminal, pal.Text
	case "kimi":
		return icons.kimi, pal.Text
	case "dsh":
		return icons.dsh, pal.Text
	case "droid":
		return icons.droid, pal.Text
	default:
		return icons.antigravity, pal.GeminiBrand
	}
}

// renderBrandIcon draws a vendor or model logo SVG in its native brand colors
// and gradients via ui.Image. Monochrome marks using currentColor (OpenAI/Codex)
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
			ui.Text(label).Style(style.FontSize(12), style.FontWeight(w), style.SingleLine(true))
		}
	})
	return btn
}

// brandSecondaryButton mirrors components.SecondaryButton for agent handoff
// pills while keeping each vendor's official brand logo in full color.
func brandSecondaryButton(pal components.Palette, label string, p Provider) ui.Element {
	btn := ui.ButtonBase().Label(label).Style(
		style.Padding(6, 11),
		style.Radius(components.RadiusControl),
		style.Background(pal.Surface),
		style.BorderWidth(1),
		style.BorderColor(pal.Border),
		style.TextColor(pal.Text),
		style.Gap(6),
		style.Align(style.Center),
		style.Cursor(style.CursorPointer),
		style.Hover(style.Background(pal.SurfaceMuted), style.BorderColor(pal.BorderStrong), style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: pal.ShadowSoft})),
		components.PressScale(0.975),
		components.HoverTransition,
	)
	btn.Children(func() {
		renderProviderIcon(p, 13, pal)
		ui.Text(label).Style(style.FontSize(12), style.FontWeight(components.WeightMedium), style.TextColor(pal.Text), style.SingleLine(true))
	})
	return btn
}
