package hook

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"unicode"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/settings"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/lazyregexp"
)

// ActOnAnnounceSetting turns announce-stop off (T135, L1055): on by default.
const ActOnAnnounceSetting = "agents.act_on_announce"

// quoteLimit is how many characters of the closing words a send-back quotes.
const quoteLimit = 160

// presentVerbs are the first-person present verbs that, after "ahora",
// "luego" or "después", announce an action now.
const presentVerbs = `(?:corro|lanzo|relanzo|aplico|hago|ejecuto|reviso|edito|escribo|implemento|arreglo|corrijo|actualizo|agrego|añado|mergeo|commiteo|pruebo|verifico|valido|compruebo|ajusto|preparo|genero|instalo|configuro|integro|despliego|publico|abro|leo|busco|delego|reintento|repito|cambio|elimino|borro|creo\s+(?:el|la|los|las|un|una)|paso\s+a|empiezo|arranco|retomo)\b`

var (
	fenceRe     = lazyregexp.New("(?s)```.*?(?:```|$)")
	paragraphRe = lazyregexp.New(`\n\s*\n`)
	listItemRe  = lazyregexp.New(`^\s*(?:[-*+•]|\d+[.)])\s+`)
	headingRe   = lazyregexp.New(`^\s*(?:#+|>)\s*`)
	sentenceRe  = lazyregexp.New(`[.!…]+["'”)\]]*\s+`)
	clauseRe    = lazyregexp.New(`(?i)\s*[;:,—–]\s+|\s+-\s+|\s+(?:y|e|and|then|luego|y luego|and then)\s+`)
	fillerRe    = lazyregexp.New(`(?i)^(?:(?:ok|okay|bien|bueno|listo|perfecto|vale|dale|entendido|hecho|done|good|great|alright|right|so|entonces|ahora|now|then|luego|ya)[,:;]?\s+)+`)

	// ownerRe is a question or a choice put to the owner: the turn waits on them.
	ownerRe = lazyregexp.New(`(?i)[?¿]|\bsi\s+(?:quieres|prefieres|te\s+parece|lo\s+apruebas|confirmas|me\s+dices|est[aá]s\s+de\s+acuerdo|lo\s+ves\s+bien|das\s+el\s+ok)\b|` +
		`\b(?:dime|av[ií]same|conf[ií]rmame|ind[ií]came)\b|\bcuando\s+(?:me\s+)?(?:confirmes|digas|apruebes|respondas|decidas)\b|` +
		`\bcon\s+tu\s+(?:ok|visto\s+bueno|aprobaci[oó]n|confirmaci[oó]n|permiso)\b|\btu\s+(?:decisi[oó]n|elecci[oó]n|llamada)\b|` +
		`\bopci[oó]n\s+(?:[a-d1-4]|uno|dos)\b|\bo\s+(?:prefieres|bien)\b|\bqu[eé]\s+prefieres\b|\bespero\s+tu\b|` +
		`\bif\s+you\s+(?:want|'d\s+like|would\s+like|prefer|agree|approve|confirm|say\s+so|like)\b|\blet\s+me\s+know\b|` +
		`\byour\s+(?:call|choice|decision|go-ahead|approval|confirmation|ok)\b|\b(?:once|after|when)\s+you\b|` +
		`\boption\s+(?:[a-d1-4]|one|two)\b|\b(?:should|shall)\s+i\b|\bdo\s+you\s+want\b|\bwould\s+you\s+like\b|\bwant\s+me\s+to\b|\bup\s+to\s+you\b`)

	// waitRe is a wait on a running job or sub-agent: the turn waits on it.
	waitRe = lazyregexp.New(`(?i)\bcuando\s+(?:termine|terminen|acabe|acaben|vuelva|vuelvan|responda|respondan|finalice|finalicen|complete|est[eé]n?\s+listos?|haya\s+terminado)\b|` +
		`\bal\s+(?:terminar|acabar|finalizar|completar|volver)\b|\ben\s+cuanto\s+(?:termine|acabe|vuelva|est[eé])\b|` +
		`\bte\s+(?:aviso|avisar[eé]|informo|informar[eé]|cuento|contar[eé])\b|\besperando\s+(?:a|al|que|el|la|los|las)\b|` +
		`\bespero\s+(?:a\s+que|que\s+termine|el\s+resultado|su\s+resultado)\b|\bmientras\s+(?:corre|termina|trabaja)\b|` +
		`\b(?:en|de)\s+(?:segundo\s+plano|background)\b|\b(?:est[aá]n?|sigue|siguen)\s+corriendo\b|` +
		`\b(?:when|once|after|as\s+soon\s+as)\s+.{0,60}?\b(?:finish(?:es|ed)?|complete[sd]?|is\s+done|are\s+done|returns?|returned|lands?|landed|reports?|comes?\s+back|ends|is\s+ready|are\s+ready)\b|` +
		`\blet\s+you\s+know\b|\breport\s+back\b|\bwait(?:ing)?\s+(?:for|on|until)\b|\bin\s+the\s+background\b|\b(?:is|are)\s+(?:still\s+)?running\b|\bstill\s+running\b`)

	// conditionRe is a sentence whose action waits on a condition.
	conditionRe = lazyregexp.New(`(?i)\b(?:si|if|cuando|when|once|unless|salvo\s+que|a\s+menos\s+que|en\s+cuanto|as\s+soon\s+as|despu[eé]s\s+de\s+que|after)\b`)

	// announceRe is a clause that opens with an action of the agent's own,
	// now; a `verb` group's verb is checked against stopVerbs.
	announceRe = lazyregexp.New(`(?i)^(?:` +
		`(?:no\s+freno\s+y\s+)?sigo(?:\s+(?:con|adelante|ahora|entonces|de\s+inmediato|en\s+seguida|enseguida|ya|directo|sin\s+parar|sin\s+frenar)\b|\W*$)|` +
		`contin[uú]o(?:\s+(?:con|ahora|entonces|adelante|ya)\b|\W*$)|` +
		`procedo(?:\s+(?:a|con|ahora|entonces)\b|\W*$)|` +
		`voy\s+a\s+(?P<verb1>\pL+)|` +
		`(?:ahora|a\s+continuaci[oó]n|enseguida|en\s+seguida|ya|luego|entonces)\s+` + presentVerbs + `|` +
		`(?:corro|lanzo|relanzo|aplico|ejecuto|implemento|arreglo|mergeo|commiteo|delego|reintento|retomo|arranco\s+con|empiezo\s+(?:con|a|por)|me\s+pongo\s+con)\b|` +
		`paso\s+a\s+\pL+(?:ar|er|ir)\b|` +
		`(?:i'll|ill|i\s+will|i'm\s+going\s+to|i\s+am\s+going\s+to|i'm\s+gonna)\s+now\b|` +
		`(?:next|now|then)\s*,?\s+(?:i'll|i\s+will|i'm\s+going\s+to)\s+(?P<verb2>\pL+)|` +
		`(?:i'll|i\s+will|i'm\s+going\s+to|i\s+am\s+going\s+to)\s+(?:go\s+ahead\s+and\s+)?(?:run|rerun|re-run|apply|fix|implement|commit|merge|push|continue|proceed|start|launch|write|update|add|create|edit|refactor|test|check|verify|build|open|read|look|investigate|dig|tackle|wire|move\s+on|finish|deploy|install|delegate|kick\s+off|spin\s+up|retry|patch|remove|delete|clean\s+up|rebase|regenerate|generate|draft|handle|address)\b|` +
		`let\s+me\s+now\s+(?P<verb3>\pL+)|` +
		`let\s+me\s+(?:go\s+ahead\s+and\s+)?(?:run|rerun|re-run|apply|fix|implement|commit|merge|push|continue|proceed|start|launch|write|update|add|create|edit|refactor|test|check|verify|build|open|read|look|investigate|dig|tackle|wire|finish|deploy|install|delegate|kick\s+off|retry|patch|remove|delete|clean\s+up|rebase|regenerate|generate|draft|handle|address)\b|` +
		`(?:continuing|proceeding|moving\s+on)(?:\s+(?:with|to|on)\b|\W*$)|on\s+to\s+the\b|next\s+up\b|` +
		`(?:now|next)\s*,?\s+(?:running|applying|fixing|implementing|committing|merging|writing|updating|adding|creating|editing|testing|checking|building|launching|starting)\b|` +
		`(?:i'm|i\s+am)\s+(?:now\s+)?(?:continuing|proceeding|moving\s+on)\b` +
		`)`)
)

// T290 (L58): the closes LeftAction reads, judged only when nothing runs.
var (
	// quoteRe is a paragraph made only of quoted lines: a message for the
	// owner to paste (a handoff), not the agent's own words.
	quoteRe = lazyregexp.New(`^(?:\s*>[^\n]*(?:\n|$))+$`)

	// leftRe is a clause that opens with a step left for the agent: its own
	// first-person future ("revisaré", "ejecutaremos", "I'll tidy"), an
	// impersonal next step ("el siguiente paso es", "lo siguiente es",
	// "Next:", "the next step is"), or work left ("queda revisar", "faltan
	// los docs", "sigue pendiente", "Remaining:", "what's left is"); the
	// `fut` verb is checked against futureStops, the `verb4` and `verb5` ones
	// against stopVerbs and leftStops.
	leftRe = lazyregexp.New(`(?i)^(?:` +
		`(?:(?:ahora|despu[eé]s|luego|a\s+continuaci[oó]n|enseguida|en\s+seguida|entonces|primero|tambi[eé]n|adem[aá]s|y)\s*,?\s+)*(?P<fut>\pL+(?:ré|remos))(?:\PL|$)|` +
		`despu[eé]s\s*,?\s+` + presentVerbs + `|` +
		`(?:el|lo|la)\s+(?:siguiente|pr[oó]xim[oa])(?:\s+\pL+)?\s+(?:es|son|ser[aá]|ser[ií]a|queda|consiste)\b|` +
		`(?:(?:los|las|el|lo|la)\s+)?(?:siguientes?|pr[oó]xim[oa]s?)(?:\s+pasos?)?\W*$|pasos\s+siguientes\W*$|` +
		`(?:(?:a[uú]n|todav[ií]a)\s+)?me\s+faltan?\s+\pL+|` +
		`quedan?(?:\s+pendientes?)?(?:\s+por)?\s+\pL+(?:ar|er|ir)\b|` +
		`(?:quedan?|faltan?|pendientes?|por\s+hacer)\W*$|` +
		`lo\s+que\s+(?:a[uú]n\s+|todav[ií]a\s+)?(?:falta|queda|no\s+se\s+ha\s+(?:cerrado|hecho|terminado|completado))\b|` +
		`(?:sigue|siguen|quedan?)\s+pendientes?\b|sigue\s+(?:el|la|con)\s+(?:[ií]tem|slice|paso|tarea|punto|fase|bloque|parte)\b|` +
		`faltan?\s+\pL+|` +
		`(?:i'll|i\s+will|we'll|we\s+will)\s+(?:now\s+|then\s+|next\s+|also\s+)?(?P<verb4>\pL+)|` +
		`i\s+still\s+(?:need|have)\s+to\s+(?P<verb5>\pL+)|` +
		`\pL+(?:\s+\S+)?\s+(?:is|are)\s+next\W*$|(?:the\s+)?\pL+(?:\s+\pL+)?\s+still\s+needs?\s+\pL+ing\b|` +
		`(?:the\s+)?next(?:\s+(?:step|thing|task|one|slice|item)s?)?\W*$|` +
		`(?:the\s+)?next\s+(?:step|thing|task|one|slice|item)s?\s+(?:is|are|would\s+be|will\s+be)\b|` +
		`(?:remaining|still\s+to\s+do|left\s+to\s+do|to\s+do|todo|pending)\W*$|` +
		`(?:what's|what\s+is)\s+(?:left|remaining)\b|what\s+remains\b|(?:it\s+)?remains\s+to\s+\pL+|still\s+(?:left|pending|to\s+do)\b` +
		`)`)

	// notNowRe is a close that says why the work stops here: a refusal or a
	// block, a stop the agent states, a handoff to a new session, or a step
	// it hands the owner ("ejecute", "habilite", "me avise", "you need to").
	notNowRe = lazyregexp.New(`(?i)\brechaz\pL*|\bbloque\pL*|\brefus\pL*|\bdenied\b|\bdeneg\pL*|\bblock(?:ed|er|s)?\b|\bguard\b|` +
		`\bno\s+(?:puedo|pude|pudo|podr[eé]|se\s+pudo|se\s+puede|es\s+posible)\b|\bcannot\b|\bcan't\b|\bcouldn't\b|\bcould\s+not\b|\bunable\b|\bimposible\b|\bsin\s+acceso\b|` +
		`\bme\s+(?:detengo|paro)\b|\bparo\s+aqu[ií]\b|\bdetenid[oa]s?\b|\blo\s+dejo\s+aqu[ií]\b|\bstop(?:ping)?\s+here\b|\bi'll\s+stop\b|\bpausad[oa]\b|\bpaused\b|\bon\s+hold\b|` +
		`/new\b|/clear\b|\bsesi[oó]n\s+nueva\b|\b(?:nueva|pr[oó]xima|otra)\s+sesi[oó]n\b|\b(?:new|next|fresh)\s+session\b|\breinici\pL*|\brestart\pL*|` +
		`\b(?:ejecute|habilite|abra|pegue|entregue|establezca|ind[ií]que(?:me)?|confirme|av[ií]se(?:me)?|revise|pruebe|reinicie|autorice|apruebe|p[aá]se(?:me|le))\b|\bme\s+avise\b|\busted\b|` +
		`\bpuedes?\s+(?:ejecutar|abrir|correr|lanzar|probar|revisar|confirmar|usar|pegar|hacer)\pL*|\bdesde\s+(?:su|tu)\s+(?:terminal|m[aá]quina|equipo)\b|\bdesde\s+el\s+host\b|\bde\s+(?:su|tu)\s+lado\b|` +
		`\bcuando\s+(?:me\s+)?(?:des|autorices|apruebes|confirmes)\b|\bsi\s+(?:me\s+)?(?:confirma|autoriza|aprueba|dice|da)s?\b|\bfalta\s+que\s+(?:termine|acabe|vuelva|responda)n?\b|\b(?:tus?|sus?)\s+(?:dos\s+)?respuestas?\b|\bvisto\s+bueno\b|\bgo-ahead\b|\b(?:risk|riesgo)s?\s*:|` +
		`\byou\s+(?:can|could|need\s+to|will\s+need\s+to|'ll\s+need\s+to|should|may\s+want\s+to)\b|\bplease\b|\bon\s+your\s+side\b|\byour\s+terminal\b`)

	// theirsRe is a step the rules give the owner, or one that destroys:
	// delivery (a push, a PR, a merge, a commit, a release, a deploy), a
	// decision, an approval or a grant, a deletion; and the hard line and
	// outward steps below. A left step that names one is a report, not work
	// the agent takes now. Go's \b is ASCII, so "PR" ends where no letter
	// follows: "Próximos" is not a PR.
	theirsRe = lazyregexp.New(`(?i)\bpush\pL*|\bprs?(?:[^\pL\pN_]|$)|\bpull\s+requests?\b|\bmerge\pL*|\bmerg[eé]o\b|\bdeploy\pL*|\bdespleg\pL*|\bdespliegue\pL*|\bpublica\pL*|\bpublish\pL*|\brelease\pL*|` +
		`\bcommit\pL*|\bsubir\b|\bsubida\b|\btag\b|\barchiv\pL*|\barchive\pL*|\bentrega\b|` +
		`\bdecid(?:ir|a|e|es)\b|\bdecisi[oó]n(?:es)?\b|\bdecisions?\b|\baprobaci[oó]n\b|\baprobar\b|\bapruebe\pL*|\bapprov(?:al|e)\b|\bautorizaci[oó]n\b|\bautorizar\b|\bautorice\b|\bauthoriz(?:ation|e)\b|\bconfirmaci[oó]n(?:es)?\b|\bconfirmar\b|\bconfirme\b|\bconfirm(?:ation)?\b|\bpermiso\pL*|\bpermission\pL*|\bgrant\pL*|\bowner\b|\bdue[nñ]o\b|\bvisto\s+bueno\b|\bgo-ahead\b|\bsign-?off\b|` +
		`\bborr\pL*|\belimin\pL*|\blimpi\pL*|\bdelet\pL*|\bremov\pL*|\bdrop\pL*|\bwipe\pL*|\bpurg\pL*|\breset\pL*|\bforce\pL*|\bforzad\pL*|` +
		// S10's hard line (L77 B2): a mode, settings or grant change, sudo,
		// what holds a credential (an environment file, a key to rotate).
		`\bjhon\s+(?:mode|settings|grant|sync|profile)\b|\byolo\b|\bsandbox\.mode\b|\bsudo\b|\.en[v]\b|\brot(?:ar|ate|ating|aci[oó]n|ation)\b|` +
		`\bcredenc\pL*|\bcredent\pL*|\btokens?\b|\bsecre\pL*|\bpasswords?\b|\bcontrase\pL*|\blogin\b|\blog\s+in\b|` +
		// A message that leaves the machine, and the owner's own review (L77 B1, B2).
		`\be-?mails?\b|\bcorreos?\b|\bslack\b|\bwhatsapp\b|\bsend\b|\benviar\b|\benv[ií]e\b|\bmandar\b|\bcomment\pL*\s+(?:on|in)\b|\bcomentar\pL*|\bissue\s+#?\d+|#\d+\b|\bticket\b|` +
		`\b(?:review|revisar|revisa)\s+(?:the\s+|el\s+)?diff\b`)

	// beforeRe cuts a left step where a later step, its purpose or a
	// qualifier begins ("antes de abrir el PR", "para confirmar que", ", sin
	// reabrir esa decisión"): theirsRe judges the step itself.
	beforeRe = lazyregexp.New(`(?i)\b(?:antes\s+de|before|prior\s+to|para|so\s+that|to\s+(?:confirm|check|verify|make\s+sure)|without)\b|,\s*sin\b`)

	// handedRe is a left step that is not the agent's to take now: handed to
	// the owner ("is yours", "falta que ejecutes", "for you to") or to others
	// ("by the team", QA), another task's, worker's or phase's, a read-only
	// request's, or about something that does not exist (L77 B3, B5).
	handedRe = lazyregexp.New(`(?i)\byours\b|\b(?:es|son)\s+(?:tuy|suy)[oa]s?\b|\btuy[oa]s?\b|\bfor\s+you\s+to\b|` +
		`\byou\s+(?:pick|choose|decide|select|review|test|try|run|check|approve|confirm|merge|push|open|look|read|tell|let|sign|log)\b|` +
		`\bque\s+(?:t[uú]|usted)\b|\bque\s+(?:lo\s+|la\s+|los\s+|las\s+|me\s+|le\s+)?(?:revis|prueb|ejecut|corr|elij|decid|aprueb|confirm|mir|ve|abr|hag|lanc|instal|configur|valid|verifiqu|pegu|copi|envi|mand|sub|reinici|inici)(?:es|as)\b|` +
		`\bme\s+(?:digas|avises|confirmes|indiques|cuentes)\b|\ben\s+(?:su|tu)\s+(?:terminal|m[aá]quina|equipo|navegador|cuenta)\b|` +
		`\bby\s+(?:the\s+)?(?:team|owner|client|customer|users?|qa|reviewers?|someone|others?)\b|\bqa\b|\bel\s+equipo\b|\bpor\s+(?:el\s+)?(?:equipo|cliente|usuario|due[nñ]o)\b|` +
		`\banother\s+(?:worker|task|agent|phase|team|session|change|person|slice)\b|\bother\s+(?:workers?|agents?|teams?|tasks?)\b|\bowns\s+it\b|` +
		`\botr[oa]s?\s+(?:tareas?|fases?|sesi[oó]n|personas?|workers?|agentes?|equipos?|cambios?)\b|\bread-only\b|\bs[oó]lo\s+lectura\b|` +
		`\bno\s+(?:hay|existe|existen|tengo|tenemos)\b|\bthere\s+(?:is|are)\s+no\b|\bdoes(?:n't|\s+not)\s+exist\b|\bnot\s+available\b|\bno\s+disponibles?\b`)

	// noneRe is a left step that says nothing is left ("Pending: none").
	noneRe = lazyregexp.New(`(?i)\b(?:none|nothing|nada|ninguno|ninguna|ning[uú]n)\b|\bn/a\b`)
)

// futureStops are the stems of first-person futures that wait, stop or ask
// ("esperaré", "quedaré", "estaré pendiente", "te avisaré").
var futureStops = []string{"esper", "qued", "estar", "parar", "deten", "dej", "ped", "pregunt", "consult", "avis", "inform", "necesit", "habr", "ser"}

// leftStops are the verbs after "I'll" that wait or stay rather than act.
var leftStops = []string{"be", "keep", "report", "ping", "stay", "remain", "respond", "answer", "defer"}

// stopVerbs are the verbs after "voy a", "next I'll" or "let me now" that
// stop, wait, or ask instead of acting.
var stopVerbs = []string{"esperar", "dejar", "parar", "detener", "frenar", "necesitar", "quedar", "pedir", "preguntar", "consultar",
	"wait", "let", "need", "stop", "pause", "leave", "hold", "know", "ask"}

// AnnouncedAction is, for a final reply (one that made no tool call), the
// closing words that announce an action of the agent's own it did not take,
// or "" when it announces none (T135, L1055). The closing part is the last
// paragraph, outside code blocks: its last sentence, the one before when
// the last is a word or three, or the line a closing list hangs from. It
// does not fire on a closing part that asks the owner a question or offers
// a choice, waits on a running job or sub-agent, or puts the action under
// a condition, nor on a finished outcome. Missing a case is preferred to a
// false send-back.
func AnnouncedAction(reply string) string {
	c, ok := closingOf(reply)
	if !ok || ownerRe.MatchString(c.text) || waitRe.MatchString(c.text) {
		return ""
	}
	for i := len(c.candidates) - 1; i >= 0; i-- {
		s := c.candidates[i]
		if conditionRe.MatchString(s) {
			continue
		}
		for _, clause := range clauseRe.Split(s, -1) {
			if announces(clause) {
				return quote(s)
			}
		}
	}
	return ""
}

// closing is a final reply's closing part: its words (the last paragraph
// outside code blocks, with the line a closing list hangs from), the
// sentences AnnouncedAction judges in it, the last three LeftAction judges,
// and whether the paragraph is a quote (a message for the owner to paste).
type closing struct {
	text             string
	candidates, tail []string
	quoted           bool
	// items are a closing list's items, judged with the line it hangs from
	// (the last of tail).
	items []string
}

// closingOf is reply's closing part; ok is false when it has no text.
func closingOf(reply string) (closing, bool) {
	text := strings.ReplaceAll(strings.ReplaceAll(reply, "’", "'"), "\r", "")
	text = fenceRe.ReplaceAllString(text, "\n\n")
	var paragraphs []string
	for _, p := range paragraphRe.Split(text, -1) {
		if strings.TrimSpace(p) != "" {
			paragraphs = append(paragraphs, p)
		}
	}
	if len(paragraphs) == 0 {
		return closing{}, false
	}
	raw := paragraphs[len(paragraphs)-1]
	last := lines(raw)
	c := closing{text: strings.Join(last, " "), quoted: quoteRe.MatchString(raw)}
	switch {
	case allItems(last) && len(paragraphs) > 1:
		// A closing list hangs from the paragraph before when it ends with ':'.
		lead := strings.Join(lines(paragraphs[len(paragraphs)-2]), " ")
		c.text = lead + " " + c.text
		if strings.HasSuffix(strings.TrimSpace(plain(lead)), ":") {
			c.candidates = lastSentences(lead)
			c.tail = c.candidates
			c.items = plainAll(last)
		}
	case len(last) > 1 && strings.HasSuffix(strings.TrimSpace(plain(last[0])), ":") && allItems(last[1:]):
		c.candidates = lastSentences(last[0])
		c.tail = c.candidates
		c.items = plainAll(last[1:])
	default:
		c.candidates = lastSentences(c.text)
		all := sentences(c.text)
		c.tail = all[max(len(all)-3, 0):]
	}
	return c, true
}

// lines are a paragraph's non-empty lines, headings' and quotes' marks off.
func lines(paragraph string) []string {
	var out []string
	for _, l := range strings.Split(paragraph, "\n") {
		if l = headingRe.ReplaceAllString(l, ""); strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	return out
}

// allItems is whether every line is a list item.
func allItems(ls []string) bool {
	for _, l := range ls {
		if !listItemRe.MatchString(l) {
			return false
		}
	}
	return len(ls) > 0
}

// plainAll is each line plain.
func plainAll(ls []string) []string {
	out := make([]string, 0, len(ls))
	for _, l := range ls {
		out = append(out, plain(l))
	}
	return out
}

// plain is text with its emphasis marks and list markers off.
func plain(s string) string {
	s = listItemRe.ReplaceAllString(s, "")
	return strings.TrimSpace(strings.NewReplacer("**", "", "__", "").Replace(s))
}

// sentences are text's sentences, its emphasis marks and list markers off.
func sentences(text string) []string {
	text = plain(text)
	var out []string
	start := 0
	for _, m := range sentenceRe.FindAllStringIndex(text, -1) {
		out = append(out, strings.TrimSpace(text[start:m[1]]))
		start = m[1]
	}
	if rest := strings.TrimSpace(text[start:]); rest != "" {
		out = append(out, rest)
	}
	return out
}

// lastSentences are the last sentence of text, and the one before it when
// the last has three words or fewer.
func lastSentences(text string) []string {
	sentences := sentences(text)
	switch n := len(sentences); {
	case n == 0:
		return nil
	case n > 1 && len(strings.Fields(sentences[n-1])) <= 3:
		return sentences[n-2:]
	default:
		return sentences[n-1:]
	}
}

// announces is whether a clause opens with an action of the agent's own.
func announces(clause string) bool {
	clause = strings.TrimLeftFunc(clause, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	m := announceRe.FindStringSubmatch(clause)
	if m == nil {
		// "ahora corro" is matched whole; "ok, ahora, sigo" past its fillers.
		m = announceRe.FindStringSubmatch(fillerRe.ReplaceAllString(clause, ""))
	}
	if m == nil {
		return false
	}
	for i, name := range announceRe.SubexpNames() {
		if !strings.HasPrefix(name, "verb") || m[i] == "" {
			continue
		}
		verb := strings.ToLower(m[i])
		for _, stop := range stopVerbs {
			if strings.HasPrefix(verb, stop) {
				return false
			}
		}
	}
	return true
}

// quote is a sentence cut to quoteLimit characters.
func quote(s string) string {
	if r := []rune(s); len(r) > quoteLimit {
		return strings.TrimSpace(string(r[:quoteLimit])) + "…"
	}
	return s
}

// LeftAction is, for a final reply, the closing sentence that leaves a step
// the agent can take now, or "" when it leaves none (T290, L58): one of the
// last three sentences of the closing part opens a clause with the agent's
// own first-person future, an impersonal next step, or work left (leftRe).
// It does not fire on what AnnouncedAction passes (a question or a choice
// for the owner, a wait, a condition), on a quote for the owner to paste,
// on a close that says why the work stops (notNowRe: a refusal, a block, a
// stop, a new session, a step handed to the owner), nor on a step that is
// not the agent's (mine): one only the owner takes, a hard-line, outward or
// destructive one, one handed to others or of another task, or "none". A
// closing list is judged by its items: it fires when one is the agent's,
// and the quote names those (L77). Missing a case is preferred to a false
// send-back; AnnounceStop sends it back only when nothing runs.
func LeftAction(reply string) string {
	c, ok := closingOf(reply)
	if !ok || c.quoted || ownerRe.MatchString(c.text) || waitRe.MatchString(c.text) || notNowRe.MatchString(c.text) {
		return ""
	}
	for i := len(c.tail) - 1; i >= 0; i-- {
		s := c.tail[i]
		if conditionRe.MatchString(s) {
			continue
		}
		for _, clause := range clauseRe.Split(s, -1) {
			if !leaves(clause) {
				continue
			}
			if !mine(s) {
				return ""
			}
			if i != len(c.tail)-1 || len(c.items) == 0 {
				return quote(s)
			}
			var steps []string
			for _, item := range c.items {
				if mine(item) {
					steps = append(steps, item)
				}
			}
			if len(steps) == 0 {
				return ""
			}
			return quote(s + " " + strings.Join(steps, "; "))
		}
	}
	return ""
}

// mine is whether a left step is the agent's to take now: not handed to
// others or of another task (handedRe), not "none" (noneRe), and not the
// owner's, hard-line, outward or destructive (theirsRe, judged up to where
// a later step or a purpose begins).
func mine(step string) bool {
	if handedRe.MatchString(step) || noneRe.MatchString(step) {
		return false
	}
	if loc := beforeRe.FindStringIndex(step); loc != nil {
		step = step[:loc[0]]
	}
	return !theirsRe.MatchString(step)
}

// leaves is whether a clause opens with a step left for the agent.
func leaves(clause string) bool {
	clause = strings.TrimLeftFunc(clause, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	m := leftRe.FindStringSubmatch(clause)
	if m == nil {
		m = leftRe.FindStringSubmatch(fillerRe.ReplaceAllString(clause, ""))
	}
	if m == nil {
		return false
	}
	for i, name := range leftRe.SubexpNames() {
		if m[i] == "" {
			continue
		}
		stops := map[string][]string{"fut": futureStops, "verb4": append(slices.Clone(stopVerbs), leftStops...), "verb5": append(slices.Clone(stopVerbs), leftStops...)}[name]
		verb := strings.ToLower(m[i])
		for _, stop := range stops {
			if strings.HasPrefix(verb, stop) {
				return false
			}
		}
	}
	return true
}

// LeftWorkReason is what a turn that ends on a step left for the agent, with
// nothing running and no question asked, is sent back with, in both
// runtimes (T290). It is safe whatever the reading (L77): it never says to
// take the step unconditionally, only when it is the agent's inside the
// authorized work; otherwise the agent says so in one line and stops.
func LeftWorkReason(closing string) string {
	return fmt.Sprintf("Jhon: the turn ended on %q with nothing running and no question asked. If that step is yours, inside the work the owner authorized, take it now. If it is the owner's (a commit, push, PR or merge the rules give them; a mode, settings or grant change; sudo; credentials; a message that leaves the machine), someone else's or another task's, or nothing is left, say so in one line and stop.", closing)
}

// nothingRuns is whether the Stop payload shows that no job, sub-agent or
// monitor of the session runs: pi's shell says so in running_tasks (a
// count, 0 when nothing runs); without it, Claude Code's transcript tells
// (backgroundRunning). Any doubt is "something may run".
func nothingRuns(p Payload) bool {
	if v, ok := p["running_tasks"]; ok {
		n, isCount := v.(float64)
		return isCount && n == 0
	}
	running, ok := backgroundRunning(p.Str("transcript_path"))
	return ok && !running
}

// transcriptScanLimit is the largest transcript backgroundRunning reads.
const transcriptScanLimit = 64 << 20

var (
	noteIDRe     = lazyregexp.New(`<tool-use-id>([^<]+)</tool-use-id>`)
	noteStatusRe = lazyregexp.New(`<status>\s*([^<\s]+)\s*</status>`)
	// liveStatusRe is a task notification's status of work still going.
	liveStatusRe = lazyregexp.New(`(?i)^(?:running|in_progress|pending|started|queued)$`)
)

// backgroundRunning is whether a Claude Code transcript shows work of the
// main session still running: a background call (a tool call with
// run_in_background, or a Monitor) whose end no later task notification
// (`<tool-use-id>` with a `<status>` past running) reported. A sub-agent's
// own entries (sidechain) are passed. ok is false when it cannot tell: no
// path, a file that cannot be read or is over transcriptScanLimit, or a line
// that is not one JSON object.
func backgroundRunning(path string) (running, ok bool) {
	if path == "" {
		return false, false
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > transcriptScanLimit {
		return false, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false, false
	}
	live := map[string]bool{}
	for _, line := range bytes.Split(data, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		if line[0] != '{' || line[len(line)-1] != '}' {
			return false, false
		}
		launch := bytes.Contains(line, []byte(`"run_in_background"`)) || bytes.Contains(line, []byte(`"Monitor"`))
		// Go's encoder writes < as \u003c; Claude Code's does not.
		note := bytes.Contains(line, []byte("<task-notification>")) || bytes.Contains(line, []byte(`\u003ctask-notification\u003e`))
		if !launch && !note {
			continue
		}
		var e struct {
			Type        string `json:"type"`
			IsSidechain bool   `json:"isSidechain"`
			Message     struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &e) != nil {
			return false, false
		}
		if e.IsSidechain {
			continue
		}
		var blocks []struct {
			Type  string         `json:"type"`
			ID    string         `json:"id"`
			Name  string         `json:"name"`
			Text  string         `json:"text"`
			Input map[string]any `json:"input"`
		}
		var text string
		if json.Unmarshal(e.Message.Content, &text) != nil {
			_ = json.Unmarshal(e.Message.Content, &blocks)
		}
		switch e.Type {
		case "assistant":
			for _, b := range blocks {
				if b.Type == "tool_use" && b.ID != "" && (b.Name == "Monitor" || b.Input["run_in_background"] == true) {
					live[b.ID] = true
				}
			}
		case "user":
			for _, b := range blocks {
				if b.Type == "text" {
					text += "\n" + b.Text
				}
			}
			for _, n := range strings.Split(text, "<task-notification>")[1:] {
				id, status := noteIDRe.FindStringSubmatch(n), noteStatusRe.FindStringSubmatch(n)
				if id != nil && status != nil && !liveStatusRe.MatchString(status[1]) {
					delete(live, strings.TrimSpace(id[1]))
				}
			}
		}
	}
	return len(live) > 0, true
}

// SendBackReason is what an announce-and-stop turn is sent back with, in
// both runtimes: the quoted closing words, act now or say why not.
func SendBackReason(closing string) string {
	return fmt.Sprintf("Jhon: you announced %q and ended the turn without doing it. Do it now, or say in one line why not.", closing)
}

// EmptyReplyReason is what a turn that ended with an empty reply (no text,
// no tool call) is sent back with, in both runtimes (KA2, L1063).
const EmptyReplyReason = "Jhon: your turn ended with an empty reply. Continue the work, or say in one line why you stopped."

// AnnounceStop is the main session's Stop hook (announce-stop, T135): a
// final reply that announces an action of the agent's own and ends the
// turn is sent back once, {"decision":"block","reason":SendBackReason},
// an empty one (no text, no tool call) with EmptyReplyReason, and one that
// ends on a step left for the agent (LeftAction) with LeftWorkReason, only
// when nothing runs (nothingRuns: pi's running_tasks, or Claude Code's
// transcript; T290). The reply
// is the payload's last_assistant_message, or, when the payload has none,
// the last reply in its transcript_path (L1063). Never after a send-back in
// the same owner turn (stop_hook_active), never in a sub-agent (agent_id,
// or SubagentStop), never with agents.act_on_announce off or settings that
// cannot be read. pi's shell calls it with the same payload
// (shell/lib/conversation/announce-stop.ts). Advisory: it always exits 0, and a failure
// (a reply that cannot be read) sends nothing back.
func AnnounceStop(_ []string, io IO) int {
	p, ok := read(io.In)
	if !ok || p.Str("hook_event_name") != "Stop" || p["stop_hook_active"] == true || strings.TrimSpace(p.Str("agent_id")) != "" {
		return 0
	}
	reply, ok := p["last_assistant_message"].(string)
	if !ok {
		if reply, ok = LastReply(p.Str("transcript_path")); !ok {
			return 0
		}
	}
	reason := EmptyReplyReason
	if strings.TrimSpace(reply) != "" {
		if closing := AnnouncedAction(reply); closing != "" {
			reason = SendBackReason(closing)
		} else if closing := LeftAction(reply); closing != "" && nothingRuns(p) {
			reason = LeftWorkReason(closing)
		} else {
			return 0
		}
	}
	if !settings.On(ActOnAnnounceSetting) {
		return 0
	}
	fmt.Fprint(io.Out, marshal(map[string]string{"decision": "block", "reason": reason}))
	return 0
}

// transcriptTail is how much of a transcript's end LastReply reads.
const transcriptTail = 1 << 20

// block is a transcript message's content block.
type block struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// LastReply is the text of a Claude Code transcript's last assistant reply:
// the text blocks of the assistant entries after the last user entry (a
// prompt or a tool result), joined by newlines, "" when they hold none (a
// reply of only thinking). ok is false when the transcript cannot be read,
// a line in that reply is not JSON, there is no such reply, or it made a
// tool call or is an API error. Only the file's last transcriptTail bytes
// are read; sub-agent (sidechain) entries and other entry types are passed.
func LastReply(path string) (string, bool) {
	if path == "" {
		return "", false
	}
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return "", false
	}
	off := max(info.Size()-transcriptTail, 0)
	data := make([]byte, info.Size()-off)
	if n, err := f.ReadAt(data, off); err != nil && !(errors.Is(err, io.EOF) && n == len(data)) {
		return "", false
	}
	if off > 0 {
		// The tail starts inside a line: drop it.
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			return "", false
		}
		data = data[i+1:]
	}
	var texts []string
	found := false
	lines := bytes.Split(data, []byte("\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		line := bytes.TrimSpace(lines[i])
		if len(line) == 0 {
			continue
		}
		var e struct {
			Type        string `json:"type"`
			IsSidechain bool   `json:"isSidechain"`
			APIError    bool   `json:"isApiErrorMessage"`
			Message     struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &e) != nil {
			return "", false
		}
		if e.IsSidechain {
			continue
		}
		if e.Type == "user" {
			break
		}
		if e.Type != "assistant" {
			continue
		}
		if e.APIError {
			return "", false
		}
		found = true
		var blocks []block
		var s string
		switch {
		case len(e.Message.Content) == 0 || string(e.Message.Content) == "null":
		case json.Unmarshal(e.Message.Content, &s) == nil:
			blocks = []block{{"text", s}}
		case json.Unmarshal(e.Message.Content, &blocks) != nil:
			return "", false
		}
		var entry []string
		for _, b := range blocks {
			switch b.Type {
			case "tool_use":
				return "", false
			case "text":
				entry = append(entry, b.Text)
			}
		}
		texts = append(entry, texts...)
	}
	if !found {
		return "", false
	}
	return strings.Join(texts, "\n"), true
}
