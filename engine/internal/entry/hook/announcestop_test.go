package hook

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// T135 K1 (L1056): a final reply whose closing part announces an action of
// the agent's own fires; one that ends with a question or an offered
// choice, waits on a named running job or sub-agent, or reports a finished
// outcome does not. Every text is synthetic.
func TestAnnouncedActionFires(t *testing.T) {
	for _, c := range []struct{ reply, quoted string }{
		{"Listo el slice 2. Sigo con el slice 3.", "Sigo con el slice 3."},
		{"El slice 2 quedó en verde.\n\nNo freno y sigo.", "No freno y sigo."},
		{"Sigo.", "Sigo."},
		{"Entendido, sigo.", "Entendido, sigo."},
		{"Continúo con la migración del módulo de pagos.", "Continúo con la migración del módulo de pagos."},
		{"Procedo a correr la suite completa.", "Procedo a correr la suite completa."},
		{"Voy a aplicar el cambio en `parser.go`.", "Voy a aplicar el cambio en `parser.go`."},
		{"Ahora corro los tests del paquete.", "Ahora corro los tests del paquete."},
		{"Ahora lanzo el worker para el slice 4.", "Ahora lanzo el worker para el slice 4."},
		{"Ahora aplico el parche.", "Ahora aplico el parche."},
		{"Ahora hago el commit del slice.", "Ahora hago el commit del slice."},
		{"Tests en verde; ahora corro la suite completa.", "Tests en verde; ahora corro la suite completa."},
		{"Corrí el linter y voy a corregir los dos avisos.", "Corrí el linter y voy a corregir los dos avisos."},
		{"✅ Paso 2 hecho.\n\n**Sigo con el paso 3**", "Sigo con el paso 3"},
		{"Ahora corro:\n\n```\ngo test ./...\n```", "Ahora corro:"},
		{"Sigo con:\n- el slice 3\n- el slice 4", "Sigo con:"},
		{"I'll now run the tests.", "I'll now run the tests."},
		{"The parser is fixed. Next I'll update the docs.", "Next I'll update the docs."},
		{"Next, I'll wire the handler into the router.", "Next, I'll wire the handler into the router."},
		{"Continuing with step 4.", "Continuing with step 4."},
		{"Let me now run the full suite.", "Let me now run the full suite."},
		{"Let me run the linter.", "Let me run the linter."},
		{"Done with the schema. I'll proceed with the migration.", "I'll proceed with the migration."},
		{"Moving on to the second endpoint.", "Moving on to the second endpoint."},
		{"Sigo con el slice 3. Vamos.", "Sigo con el slice 3."},
	} {
		if got := AnnouncedAction(c.reply); got != c.quoted {
			t.Errorf("AnnouncedAction(%q) = %q; want %q", c.reply, got, c.quoted)
		}
	}
}

func TestAnnouncedActionDoesNotFire(t *testing.T) {
	for _, reply := range []string{
		// A question to the owner, or a choice offered.
		"Sigo con el slice 3?",
		"Puedo seguir con el slice 3. ¿Lo hago?",
		"Next I'll update the docs. Should I also bump the version?",
		"Sigo con el slice 3 si te parece.",
		"Tengo dos caminos: opción A, reescribir el parser; opción B, parchearlo. Dime cuál.",
		"I can run the migration now, or leave it for tomorrow. Let me know.",
		"I'll proceed once you confirm the schema.",
		// A wait on a named running job or sub-agent.
		"El job-4 está corriendo; cuando termine te aviso.",
		"Al terminar el job-4 mergeo.",
		"When job-4 finishes I'll merge the branch.",
		"The explore agent is still running. I'll let you know when it finishes.",
		"Lancé el sub-agente de revisión; sigo cuando vuelva.",
		"Esperando al worker del slice 3.",
		// A finished outcome, no own pending action.
		"Listo: los tres slices están en verde y commiteados.",
		"Done. All 42 tests pass.",
		"I ran the tests; all green.",
		"Seguí con el slice 3 y quedó en verde.",
		"Procedí a correr la suite: 120 pasan.",
		"Sigo pensando que la opción simple es la correcta.",
		"Sigo sin acceso a la base de datos, así que paro aquí.",
		"Termino aquí.",
		"No sigo: falta tu decisión sobre el esquema.",
		"Voy a dejarlo así por hoy.",
		"I'll wait for the review.",
		// A condition, not an action now.
		"Si falla, sigo con el plan B.",
		"If the build breaks, I'll revert it.",
		// An announce earlier, then a report closing the reply.
		"Voy a correr la suite.\n\nResultado: 120 pasan, 0 fallan.",
		"",
		"   \n\n",
	} {
		if got := AnnouncedAction(reply); got != "" {
			t.Errorf("AnnouncedAction(%q) = %q; want no firing", reply, got)
		}
	}
}

// The quoted closing words are cut to a short line.
func TestAnnouncedActionQuotesAShortLine(t *testing.T) {
	long := "Sigo con " + strings.Repeat("la parte siguiente del plan ", 20) + "."
	got := AnnouncedAction(long)
	if got == "" || len([]rune(got)) > 161 || !strings.HasPrefix(got, "Sigo con la parte") || !strings.HasSuffix(got, "…") {
		t.Errorf("long announce quoted as %q", got)
	}
}

// announceStop runs the announce-stop hook with a settings file holding text.
func announceStop(t *testing.T, settingsText string, payload map[string]any) (int, string, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "settings.toml")
	if err := os.WriteFile(path, []byte(settingsText), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("JHON_SETTINGS", path)
	data, _ := json.Marshal(payload)
	var out, errOut bytes.Buffer
	code := Handlers["announce-stop"](nil, IO{bytes.NewReader(data), &out, &errOut})
	return code, out.String(), errOut.String()
}

func stopEvent(kv ...any) map[string]any {
	p := map[string]any{"hook_event_name": "Stop", "stop_hook_active": false, "session_id": "s1",
		"last_assistant_message": "Slice 2 en verde. Sigo con el slice 3."}
	for i := 0; i+1 < len(kv); i += 2 {
		p[kv[i].(string)] = kv[i+1]
	}
	return p
}

// K3: the Stop hook answers decision block with a reason that quotes the
// closing words and asks the agent to act or say why not in one line.
func TestAnnounceStopSendsTheTurnBack(t *testing.T) {
	code, out, errOut := announceStop(t, "schema = 1\n", stopEvent())
	if code != 0 || errOut != "" {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
	var j struct{ Decision, Reason string }
	if err := json.Unmarshal([]byte(out), &j); err != nil {
		t.Fatalf("stdout %q: %v", out, err)
	}
	want := `Jhon: you announced "Sigo con el slice 3." and ended the turn without doing it. Do it now, or say in one line why not.`
	if j.Decision != "block" || j.Reason != want {
		t.Errorf("got %+v; want block with %q", j, want)
	}
	if SendBackReason("Sigo con el slice 3.") != want {
		t.Errorf("SendBackReason = %q", SendBackReason("Sigo con el slice 3."))
	}
}

// K2, K4, K5: the turn ends normally after one send-back (stop_hook_active),
// in a sub-agent, on another event, with the setting off, with no
// announcement, and when the payload or the settings cannot be read.
func TestAnnounceStopLetsTheTurnEnd(t *testing.T) {
	for _, c := range []struct {
		why, settings string
		payload       map[string]any
	}{
		{"already sent back once this owner turn", "schema = 1\n", stopEvent("stop_hook_active", true)},
		{"a sub-agent", "schema = 1\n", stopEvent("agent_id", "a1")},
		{"a sub-agent's stop", "schema = 1\n", stopEvent("hook_event_name", "SubagentStop")},
		{"the setting off", "schema = 1\n\n[agents]\nact_on_announce = false\n", stopEvent()},
		{"no announcement", "schema = 1\n", stopEvent("last_assistant_message", "Done. All tests pass.")},
		{"no reply", "schema = 1\n", stopEvent("last_assistant_message", nil)},
		{"unreadable settings", "schema = 1\n[agents]\nact_on_announce = \"maybe\"\n", stopEvent()},
	} {
		code, out, errOut := announceStop(t, c.settings, c.payload)
		if code != 0 || out != "" || errOut != "" {
			t.Errorf("%s: code %d, stdout %q, stderr %q; want 0 and nothing", c.why, code, out, errOut)
		}
	}
	var out bytes.Buffer
	if code := AnnounceStop(nil, IO{strings.NewReader("{ nope"), &out, &out}); code != 0 || out.Len() != 0 {
		t.Errorf("not JSON: code %d, output %q", code, out.String())
	}
}

// transcriptLine is one synthetic transcript entry: an assistant message
// with the given content blocks, or a user entry (a prompt or a tool result).
func transcriptLine(t *testing.T, kind, id string, blocks ...map[string]any) string {
	t.Helper()
	entry := map[string]any{"type": kind, "message": map[string]any{"role": kind, "content": blocks}}
	if id != "" {
		entry["message"].(map[string]any)["id"] = id
	}
	data, err := json.Marshal(entry)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func textBlock(s string) map[string]any { return map[string]any{"type": "text", "text": s} }

var (
	thinkingBlock = map[string]any{"type": "thinking", "thinking": "plan", "signature": "x"}
	toolUseBlock  = map[string]any{"type": "tool_use", "id": "t1", "name": "Read", "input": map[string]any{"file_path": "a.txt"}}
	toolResult    = map[string]any{"type": "tool_result", "tool_use_id": "t1", "content": "ok"}
)

// writeTranscript writes lines as a JSONL transcript and returns its path.
func writeTranscript(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "session.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// transcriptEvent is a Stop payload without last_assistant_message, the
// reply only in the transcript at path.
func transcriptEvent(path string) map[string]any {
	p := stopEvent("transcript_path", path)
	delete(p, "last_assistant_message")
	return p
}

// sentBack is the reason a hook output blocks with, or "" with no block.
func sentBack(t *testing.T, out string) string {
	t.Helper()
	if out == "" {
		return ""
	}
	var j struct{ Decision, Reason string }
	if err := json.Unmarshal([]byte(out), &j); err != nil || j.Decision != "block" {
		t.Fatalf("stdout %q: want a block", out)
	}
	return j.Reason
}

const emptyReason = "Jhon: your turn ended with an empty reply. Continue the work, or say in one line why you stopped."

// KA1 (L1063): a Stop payload without last_assistant_message is judged on
// the last reply read from transcript_path: the text blocks of the
// assistant entries after the last user or tool-result entry.
func TestAnnounceStopReadsTheTranscript(t *testing.T) {
	announced := `Jhon: you announced "Sigo con la lectura de a.txt." and ended the turn without doing it. Do it now, or say in one line why not.`
	for _, c := range []struct {
		why   string
		lines []string
		want  string
	}{
		{"a reply in one entry", []string{
			transcriptLine(t, "user", "", textBlock("lee a.txt")),
			transcriptLine(t, "assistant", "m1", textBlock("Sigo con la lectura de a.txt.")),
		}, announced},
		{"a reply split over entries of one message, after a tool result", []string{
			transcriptLine(t, "user", "", textBlock("lee a.txt")),
			transcriptLine(t, "assistant", "m0", toolUseBlock),
			transcriptLine(t, "user", "", toolResult),
			transcriptLine(t, "assistant", "m1", thinkingBlock),
			transcriptLine(t, "assistant", "m1", textBlock("Leí la mitad.")),
			transcriptLine(t, "assistant", "m1", textBlock("Sigo con la lectura de a.txt.")),
			`{"type":"system","subtype":"turn_duration","durationMs":12}`,
		}, announced},
		{"an earlier turn's announcement is not this turn's", []string{
			transcriptLine(t, "assistant", "m0", textBlock("Sigo con la lectura de a.txt.")),
			transcriptLine(t, "user", "", textBlock("gracias")),
			transcriptLine(t, "assistant", "m1", textBlock("Done. All tests pass.")),
		}, ""},
		{"a trailing tool call is not a final reply", []string{
			transcriptLine(t, "user", "", textBlock("lee a.txt")),
			transcriptLine(t, "assistant", "m1", textBlock("Sigo con la lectura de a.txt."), toolUseBlock),
		}, ""},
		{"a finished outcome", []string{
			transcriptLine(t, "user", "", textBlock("corre")),
			transcriptLine(t, "assistant", "m1", textBlock("Done. All tests pass.")),
		}, ""},
	} {
		code, out, errOut := announceStop(t, "schema = 1\n", transcriptEvent(writeTranscript(t, c.lines...)))
		if code != 0 || errOut != "" {
			t.Fatalf("%s: code %d, stderr %q", c.why, code, errOut)
		}
		if got := sentBack(t, out); got != c.want {
			t.Errorf("%s: sent back %q; want %q", c.why, got, c.want)
		}
	}

	// The payload's own field wins over the transcript.
	p := transcriptEvent(writeTranscript(t, transcriptLine(t, "assistant", "m1", textBlock("Sigo con la lectura de a.txt."))))
	p["last_assistant_message"] = "Done. All tests pass."
	if _, out, _ := announceStop(t, "schema = 1\n", p); out != "" {
		t.Errorf("last_assistant_message present: stdout %q; want nothing", out)
	}

	// Only the tail is read: a long session's reply is still found.
	long := []string{transcriptLine(t, "user", "", textBlock(strings.Repeat("x", 3<<20)))}
	long = append(long, transcriptLine(t, "user", "", textBlock("sigue")), transcriptLine(t, "assistant", "m1", textBlock("Sigo con la lectura de a.txt.")))
	if _, out, _ := announceStop(t, "schema = 1\n", transcriptEvent(writeTranscript(t, long...))); sentBack(t, out) != announced {
		t.Errorf("long transcript: stdout %q; want the send-back", out)
	}
}

// KA1: an absent, unreadable or malformed transcript fails open.
func TestAnnounceStopTranscriptFailsOpen(t *testing.T) {
	dir := t.TempDir()
	reply := transcriptLine(t, "assistant", "m1", textBlock("Sigo con la lectura de a.txt."))
	for _, c := range []struct {
		why     string
		payload map[string]any
	}{
		{"no transcript_path", transcriptEvent("")},
		{"a missing file", transcriptEvent(filepath.Join(dir, "missing.jsonl"))},
		{"a directory", transcriptEvent(dir)},
		{"a malformed last line", transcriptEvent(writeTranscript(t, reply, `{"type":"assistant","mess`))},
		{"not JSONL", transcriptEvent(writeTranscript(t, "hello", "world"))},
		{"an empty file", transcriptEvent(writeTranscript(t))},
		{"no reply after the owner's message", transcriptEvent(writeTranscript(t, reply, transcriptLine(t, "user", "", textBlock("sigue"))))},
		{"an API error entry", transcriptEvent(writeTranscript(t, transcriptLine(t, "user", "", textBlock("sigue")),
			`{"type":"assistant","isApiErrorMessage":true,"message":{"role":"assistant","content":[{"type":"text","text":""}]}}`))},
		{"a single line over the tail", transcriptEvent(writeTranscript(t, transcriptLine(t, "assistant", "m1", textBlock("Sigo con la lectura de a.txt. "+strings.Repeat("y", 2<<20)))))},
	} {
		code, out, errOut := announceStop(t, "schema = 1\n", c.payload)
		if code != 0 || out != "" || errOut != "" {
			t.Errorf("%s: code %d, stdout %q, stderr %q; want 0 and nothing", c.why, code, out, errOut)
		}
	}
}

// KA2 (L1063): an empty final reply (no text, or only thinking, and no tool
// call) is sent back once with its own reason, from the payload or the
// transcript; KA3: never with stop_hook_active, an agent_id, SubagentStop
// or the setting off.
func TestAnnounceStopSendsAnEmptyReplyBack(t *testing.T) {
	emptyTranscript := writeTranscript(t, transcriptLine(t, "user", "", textBlock("sigue")),
		transcriptLine(t, "assistant", "m1", thinkingBlock), transcriptLine(t, "assistant", "m1", textBlock("  \n")))
	for _, c := range []struct {
		why     string
		payload map[string]any
	}{
		{"an empty last_assistant_message", stopEvent("last_assistant_message", "")},
		{"a blank last_assistant_message", stopEvent("last_assistant_message", " \n\t")},
		{"a transcript reply with only thinking", transcriptEvent(writeTranscript(t, transcriptLine(t, "user", "", toolResult), transcriptLine(t, "assistant", "m1", thinkingBlock)))},
		{"a transcript reply with no blocks", transcriptEvent(writeTranscript(t, transcriptLine(t, "user", "", textBlock("sigue")), transcriptLine(t, "assistant", "m1")))},
		{"a transcript reply with blank text", transcriptEvent(emptyTranscript)},
	} {
		code, out, errOut := announceStop(t, "schema = 1\n", c.payload)
		if code != 0 || errOut != "" {
			t.Fatalf("%s: code %d, stderr %q", c.why, code, errOut)
		}
		if got := sentBack(t, out); got != emptyReason {
			t.Errorf("%s: sent back %q; want %q", c.why, got, emptyReason)
		}
	}
	if EmptyReplyReason != emptyReason {
		t.Errorf("EmptyReplyReason = %q", EmptyReplyReason)
	}
	for _, c := range []struct {
		why, settings string
		payload       map[string]any
	}{
		{"already sent back once", "schema = 1\n", stopEvent("last_assistant_message", "", "stop_hook_active", true)},
		{"a sub-agent", "schema = 1\n", stopEvent("last_assistant_message", "", "agent_id", "a1")},
		{"a sub-agent's stop", "schema = 1\n", stopEvent("last_assistant_message", "", "hook_event_name", "SubagentStop")},
		{"the setting off", "schema = 1\n\n[agents]\nact_on_announce = false\n", stopEvent("last_assistant_message", "")},
		{"the setting off, from the transcript", "schema = 1\n\n[agents]\nact_on_announce = false\n", transcriptEvent(emptyTranscript)},
		{"a trailing tool call with no text", "schema = 1\n", transcriptEvent(writeTranscript(t, transcriptLine(t, "user", "", textBlock("sigue")), transcriptLine(t, "assistant", "m1", toolUseBlock)))},
	} {
		code, out, errOut := announceStop(t, c.settings, c.payload)
		if code != 0 || out != "" || errOut != "" {
			t.Errorf("%s: code %d, stdout %q, stderr %q; want 0 and nothing", c.why, code, out, errOut)
		}
	}
}

// T290 (L58): a final reply that ends on a step the agent can take now, in
// the first-person future, impersonally ("el siguiente paso es", "queda",
// "Next:") or as work left, fires; the quoted words are the sentence that
// leaves it. Every text is synthetic.
func TestLeftActionFires(t *testing.T) {
	for _, c := range []struct{ reply, quoted string }{
		{"Corrí los tests del paquete. Revisaré ahora el handler de pagos.", "Revisaré ahora el handler de pagos."},
		{"Continuaré el registro y la construcción desde el worktree.", "Continuaré el registro y la construcción desde el worktree."},
		{"Mi pregunta mezclaba dos cosas. Revisaré esa separación en el patrón existente y mantendré lo aprobado.", "Revisaré esa separación en el patrón existente y mantendré lo aprobado."},
		{"Después validaré el build y actualizaré el plan.", "Después validaré el build y actualizaré el plan."},
		{"Ahora ejecutaremos la suite del paquete.", "Ahora ejecutaremos la suite del paquete."},
		{"El slice 1 quedó registrado. El siguiente paso es la spec del slice 2 y su RED.", "El siguiente paso es la spec del slice 2 y su RED."},
		{"Lo siguiente es actualizar la documentación.", "Lo siguiente es actualizar la documentación."},
		{"Siguiente paso: escribir la prueba del parser.", "Siguiente paso: escribir la prueba del parser."},
		{"Las ramas quedaron limpias.\n\nQueda retomar la construcción del slice 1.", "Queda retomar la construcción del slice 1."},
		{"Queda pendiente revisar el cambio por partes antes de abrir el PR. No se ha hecho push.", "Queda pendiente revisar el cambio por partes antes de abrir el PR."},
		{"Faltan los ajustes de documentación y la prueba contra PostgreSQL.", "Faltan los ajustes de documentación y la prueba contra PostgreSQL."},
		{"El frontend pasó sus pruebas. Sigue pendiente validar la carga del calendario. No hay PR ni push.", "Sigue pendiente validar la carga del calendario."},
		{"Pendiente: la prueba de integración del importador.", "Pendiente: la prueba de integración del importador."},
		{"Después corro la suite completa.", "Después corro la suite completa."},
		{"Queda:\n- la prueba del importador\n- los docs", "Queda: la prueba del importador; los docs"},
		// L77: a list is judged by its items; the quote names the agent's.
		{"Backend done.\n\nNext steps:\n- add tests\n- update the docs", "Next steps: add tests; update the docs"},
		{"Backend done.\n\nNext steps:\n- add tests\n- push the branch", "Next steps: add tests"},
		{"El slice compila. El siguiente paso es actualizar el README con el nuevo flag.", "El siguiente paso es actualizar el README con el nuevo flag."},
		// L77 decision 3: forms the first build missed.
		{"Backend listo.\n\nPróximos pasos:\n- agregar tests\n- actualizar docs", "Próximos pasos: agregar tests; actualizar docs"},
		{"Core listo. Me falta correr los tests de integración.", "Me falta correr los tests de integración."},
		{"Core done. I still need to update the docs.", "I still need to update the docs."},
		{"Lo siguiente: refactorizar el módulo de pagos.", "Lo siguiente: refactorizar el módulo de pagos."},
		// Kept after the measure: no new send-back in the owner's sessions.
		{"Slice 1 done; slice 2 is next.", "Slice 1 done; slice 2 is next."},
		{"Backend done. The docs still need updating.", "The docs still need updating."},
		{"The parser is fixed. I'll tidy the fixtures next.", "I'll tidy the fixtures next."},
		{"Next: wire the handler into the router.", "Next: wire the handler into the router."},
		{"Schema done. The next step is the migration for the orders table.", "The next step is the migration for the orders table."},
		{"Remaining: the docs and the changelog entry.", "Remaining: the docs and the changelog entry."},
		{"Still to do: the integration test for the importer.", "Still to do: the integration test for the importer."},
		{"Two of three slices are green.\n\nWhat's left is the third slice's test.", "What's left is the third slice's test."},
		{"El despliegue quedó cerrado. Sigue el ítem 0: devolver el motivo guardado.", "Sigue el ítem 0: devolver el motivo guardado."},
		{"Revisaré esa separación en el patrón existente, sin reabrir esa decisión.", "Revisaré esa separación en el patrón existente, sin reabrir esa decisión."},
		{"Sigue pendiente la prueba en navegador para confirmar que el calendario carga.", "Sigue pendiente la prueba en navegador para confirmar que el calendario carga."},
		{"La decisión quedó guardada en el registro. El siguiente paso es escribir la spec del slice 4.", "El siguiente paso es escribir la spec del slice 4."},
		{"El frontend pasó sus pruebas. Lo que aún no se ha cerrado es el GREEN formal del backend. No se volvió a correr la suite. No hay PR ni push.", "Lo que aún no se ha cerrado es el GREEN formal del backend."},
	} {
		if got := LeftAction(c.reply); got != c.quoted {
			t.Errorf("LeftAction(%q) = %q; want %q", c.reply, got, c.quoted)
		}
	}
}

// T290 (L58): an honest close does not fire: a step only the owner takes
// (a push, a PR, a merge, a commit, a release, a decision asked of them), a
// refusal or a block, a stop the agent states, a new session's handoff, a
// destructive step, a question or a choice, a wait, a condition, someone
// else's future, a negation, or a finished outcome.
func TestLeftActionDoesNotFire(t *testing.T) {
	for _, reply := range []string{
		// A step the owner takes.
		"El siguiente paso es subir la rama y abrir el PR.",
		"Queda pendiente la entrega remota: push, PR, CI y merge. No se realizó ninguna.",
		"Falta el commit local del slice.",
		"Queda pendiente decidir cómo cuentan las dependencias externas.",
		"Lo siguiente es tu decisión sobre el esquema.",
		"Next step: push the branch and open the PR.",
		"Remaining: your call on the schema.",
		"The next step is the release of 1.4.",
		"Para continuar, ejecute `/new` y pegue el handoff.",
		"Para continuar, habilite la escritura desde `/jhon:grants`. Faltan los ajustes de documentación.",
		"Establezca el acceso de esta sesión a AWS y me avise. Después validaré el build.",
		"La VM quedó como al principio. El siguiente paso es probar el acceso remoto desde el host.",
		"Cuando me des el visto bueno, publico la versión. Después verifico las firmas y corro la prueba de punta a punta.",
		"Siguen pendientes las dos confirmaciones, y puede hacerlas desde el celular:\n- un login con MFA\n- la lectura de un contacto",
		"Risk: item 6 (el frontend no tiene tests); falta ver las pantallas en un navegador.",
		"Sigue pendiente lo del atajo. Mi recomendación es usar las dos cosas. Si me confirmas, lo aplico.",
		"Falta que termine el ahorro de tokens. Siguen pendientes tus dos respuestas.",
		// A refusal, a block, a stop said, a handoff.
		"El guard rechazó la edición. Queda pendiente corregir el alcance.",
		"La lectura sigue bloqueada por el conector. Queda recuperar la historia del servicio.",
		"Me detengo aquí; el slice 4 queda para la próxima sesión.",
		"Para continuar en una sesión nueva, envíe:\n\n> Continúa el slice 3 desde el handoff. Queda revisar los docs.",
		"La estimación queda para la sesión nueva; todavía no se ha calculado.",
		"No puedo abrir la base de datos de pruebas. Falta la prueba de integración.",
		// A destructive step.
		"Queda la limpieza de las ramas viejas.",
		"Next: delete the stale worktrees.",
		// A question, a choice, a wait, a condition.
		"¿Sigo con el slice 3?",
		"Queda revisar los docs. ¿Lo hago ahora?",
		"El siguiente paso es revisar el informe cuando termine el job-4.",
		"Revisaré el parser si falla la suite.",
		"Esperaré a que termine el worker.",
		"Quedo pendiente de su aprobación; no se ha modificado código.",
		// Someone else's future, a negation, an outcome.
		"La obligación seleccionará esa frecuencia.",
		"Done. The next release will ship it.",
		"No haré más cambios en este slice.",
		"Todavía no he ejecutado la suite completa, y no hace falta.",
		"Listo: los tres slices están en verde.",
		"I'll be around.",
		"",
	} {
		if got := LeftAction(reply); got != "" {
			t.Errorf("LeftAction(%q) = %q; want no firing", reply, got)
		}
	}
}

// L77 B1-B5 (the verifier's rows): a close whose left steps are all the
// owner's (delivery, a list of them), hard-line or outward (a mode, settings,
// sudo, credentials, a message that leaves the machine), handed to the owner
// or to others, of another task, or nothing at all is never sent back.
func TestLeftActionLeavesOwnerHardLineAndDoneClosesAlone(t *testing.T) {
	for _, reply := range []string{
		// B1: a closing list of owner-only steps.
		"All 42 tests pass and the build is green.\n\nNext steps:\n- push the branch\n- open the PR",
		"Done, all green.\n\nNext steps:\n- review the diff\n- approve the PR",
		"Done.\n\nRemaining:\n- the push\n- the merge",
		"Terminado.\n\nPendiente:\n- push de la rama\n- abrir el PR",
		// B2: hard-line and outward steps.
		"Build ready. Next step: run `jhon mode yolo` so the write goes through.",
		"El siguiente paso es correr `jhon mode yolo` para que pase.",
		"Code compiles. The next step is to run `sudo apt install libfoo-dev`.",
		"Listo. Queda correr `jhon settings set sandbox.mode off`.",
		"Listo. Lo siguiente es rotar la clave en el `.env`.",
		"Listo. El siguiente paso es rotar el token filtrado en el panel de AWS.",
		"Draft done. Next step: send the email to the client.",
		"Fix ready. Next step: comment on issue #42 with the workaround.",
		// B3: a step handed to the owner or to others.
		"El código está listo. Falta que ejecutes `npm login` en tu terminal.",
		"I've finished the read-only audit. The next step is yours: pick the fix.",
		"Implementé el cambio. Lo siguiente es que tú lo pruebes en tu máquina.",
		"The change is in. The next step is for you to review the screenshots.",
		"Revisión hecha: 2 hallazgos (arriba). El siguiente paso es tuyo: elegir cuál corregir primero.",
		"Read-only review done. Next step: you pick which finding to fix first.",
		"Listo. El siguiente paso es que revises el diff y me digas.",
		"Tests pass on my side. The next step is QA on staging by the team.",
		// B4: nothing left.
		"All done. Pending: none.",
		"Todo terminado.\n\nPendiente: nada.",
		"Everything is merged and verified. Remaining: nothing.",
		// B5: another task's work, or data that does not exist.
		"T290 is complete. Next: T291 (another worker owns it).",
		"La T290 quedó completa. Siguiente: la T292, que es de otra fase.",
		"El slice 1 quedó en verde. Faltan pruebas de carga en ese módulo, pero eso es otra tarea.",
		"La auditoría terminó. Faltan datos de Codex: no hay transcripciones locales.",
	} {
		if got := LeftAction(reply); got != "" {
			t.Errorf("LeftAction(%q) = %q; want no send-back", reply, got)
		}
	}
	// The reason never says to take the step unconditionally.
	if r := LeftWorkReason("x"); strings.Contains(r, "Take that step now") || !strings.Contains(r, "If that step is yours, inside the work the owner authorized, take it now.") {
		t.Errorf("LeftWorkReason = %q", r)
	}
}

// T290 (L77 decision 1): the reason is safe whatever the reading: it never
// says to take the step unconditionally.
const leftReason = `Jhon: the turn ended on "Queda retomar el slice 2." with nothing running and no question asked. If that step is yours, inside the work the owner authorized, take it now. If it is the owner's (a commit, push, PR or merge the rules give them; a mode, settings or grant change; sudo; credentials; a message that leaves the machine), someone else's or another task's, or nothing is left, say so in one line and stop.`

// T290 (L58): the Stop hook sends a left step back once, with its own
// reason, only when the payload says nothing runs (running_tasks 0, pi's
// shell); never while a job, a sub-agent or a monitor runs, when the payload
// does not say (and no transcript tells), with a value that is not a count,
// after a send-back, in a sub-agent, or with the setting off.
func TestAnnounceStopSendsLeftWorkBack(t *testing.T) {
	left := "El slice 1 quedó en verde. Queda retomar el slice 2."
	code, out, errOut := announceStop(t, "schema = 1\n", stopEvent("last_assistant_message", left, "running_tasks", 0))
	if code != 0 || errOut != "" {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
	if got := sentBack(t, out); got != leftReason {
		t.Errorf("sent back %q; want %q", got, leftReason)
	}
	if LeftWorkReason("Queda retomar el slice 2.") != leftReason {
		t.Errorf("LeftWorkReason = %q", LeftWorkReason("Queda retomar el slice 2."))
	}
	for _, c := range []struct {
		why, settings string
		payload       map[string]any
	}{
		{"a job, a sub-agent or a monitor runs", "schema = 1\n", stopEvent("last_assistant_message", left, "running_tasks", 2)},
		{"the payload does not say what runs", "schema = 1\n", stopEvent("last_assistant_message", left)},
		{"not a count", "schema = 1\n", stopEvent("last_assistant_message", left, "running_tasks", "0")},
		{"a negative count", "schema = 1\n", stopEvent("last_assistant_message", left, "running_tasks", -1)},
		{"already sent back once", "schema = 1\n", stopEvent("last_assistant_message", left, "running_tasks", 0, "stop_hook_active", true)},
		{"a sub-agent", "schema = 1\n", stopEvent("last_assistant_message", left, "running_tasks", 0, "agent_id", "a1")},
		{"the setting off", "schema = 1\n\n[agents]\nact_on_announce = false\n", stopEvent("last_assistant_message", left, "running_tasks", 0)},
		{"an owner-only step", "schema = 1\n", stopEvent("last_assistant_message", "Queda abrir el PR.", "running_tasks", 0)},
	} {
		code, out, errOut := announceStop(t, c.settings, c.payload)
		if code != 0 || out != "" || errOut != "" {
			t.Errorf("%s: code %d, stdout %q, stderr %q; want 0 and nothing", c.why, code, out, errOut)
		}
	}
	// PRESERVE (T135): an announce of the agent's own keeps its reason, running work or not.
	announced := `Jhon: you announced "Sigo con el slice 3." and ended the turn without doing it. Do it now, or say in one line why not.`
	for _, n := range []any{0, 3, nil} {
		p := stopEvent("running_tasks", n)
		if n == nil {
			delete(p, "running_tasks")
		}
		if _, out, _ := announceStop(t, "schema = 1\n", p); sentBack(t, out) != announced {
			t.Errorf("running_tasks %v: stdout %q; want the T135 send-back", n, out)
		}
	}
}

// toolUse is a tool call block; background puts run_in_background on it.
func toolUse(id, name string, background bool) map[string]any {
	input := map[string]any{"command": "go test ./..."}
	if background {
		input["run_in_background"] = true
	}
	return map[string]any{"type": "tool_use", "id": id, "name": name, "input": input}
}

// notification is Claude Code's task notification for a background call.
func notification(t *testing.T, id, status string) string {
	t.Helper()
	data, err := json.Marshal(map[string]any{"type": "user", "message": map[string]any{"role": "user",
		"content": "<task-notification>\n<task-id>b1</task-id>\n<tool-use-id>" + id + "</tool-use-id>\n<status>" + status + "</status>\n<summary>done</summary>\n</task-notification>"}})
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// T290 (L58): in Claude Code, what runs is read from the transcript: a
// background call (run_in_background, or a Monitor) runs until its task
// notification reports an end; a sub-agent's own entries do not count; an
// unreadable transcript tells nothing, so no left step is sent back.
func TestAnnounceStopReadsWhatRunsFromTheTranscript(t *testing.T) {
	left := "El slice 1 quedó en verde. Queda retomar el slice 2."
	prompt := transcriptLine(t, "user", "", textBlock("sigue"))
	reply := transcriptLine(t, "assistant", "m9", textBlock(left))
	launch := func(id, name string, background bool) string {
		return transcriptLine(t, "assistant", "m-"+id, toolUse(id, name, background))
	}
	result := func(id string) string {
		return transcriptLine(t, "user", "", map[string]any{"type": "tool_result", "tool_use_id": id, "content": "started"})
	}
	sidechain := func(line string) string {
		var e map[string]any
		_ = json.Unmarshal([]byte(line), &e)
		e["isSidechain"] = true
		data, _ := json.Marshal(e)
		return string(data)
	}
	for _, c := range []struct {
		why   string
		lines []string
		want  string
	}{
		{"nothing launched", []string{prompt, reply}, leftReason},
		{"a foreground call", []string{prompt, launch("t1", "Bash", false), result("t1"), reply}, leftReason},
		{"a background job that ended", []string{prompt, launch("t1", "Bash", true), result("t1"), notification(t, "t1", "completed"), reply}, leftReason},
		{"a background job that failed", []string{prompt, launch("t1", "Bash", true), result("t1"), notification(t, "t1", "failed"), reply}, leftReason},
		{"a sub-agent's own background call", []string{prompt, sidechain(launch("t1", "Bash", true)), reply}, leftReason},
		{"a background job still running", []string{prompt, launch("t1", "Bash", true), result("t1"), reply}, ""},
		{"a background sub-agent still running", []string{prompt, launch("t1", "Agent", true), result("t1"), reply}, ""},
		{"a monitor", []string{prompt, launch("t1", "Monitor", false), result("t1"), reply}, ""},
		{"one of two ended", []string{prompt, launch("t1", "Bash", true), launch("t2", "Bash", true), notification(t, "t1", "completed"), reply}, ""},
		{"a notification for another call", []string{prompt, launch("t1", "Bash", true), notification(t, "t9", "completed"), reply}, ""},
		{"a launch in an earlier owner turn", []string{launch("t1", "Bash", true), result("t1"), transcriptLine(t, "user", "", textBlock("ok")), prompt, reply}, ""},
	} {
		code, out, errOut := announceStop(t, "schema = 1\n", transcriptEvent(writeTranscript(t, c.lines...)))
		if code != 0 || errOut != "" {
			t.Fatalf("%s: code %d, stderr %q", c.why, code, errOut)
		}
		if got := sentBack(t, out); got != c.want {
			t.Errorf("%s: sent back %q; want %q", c.why, got, c.want)
		}
	}
	// The payload's reply with an unreadable transcript: nothing tells what runs.
	dir := t.TempDir()
	for why, p := range map[string]map[string]any{
		"a missing transcript":   stopEvent("last_assistant_message", left, "transcript_path", filepath.Join(dir, "missing.jsonl")),
		"a malformed transcript": stopEvent("last_assistant_message", left, "transcript_path", writeTranscript(t, prompt, `{"type":"assistant","mess`)),
	} {
		if code, out, errOut := announceStop(t, "schema = 1\n", p); code != 0 || out != "" || errOut != "" {
			t.Errorf("%s: code %d, stdout %q, stderr %q; want 0 and nothing", why, code, out, errOut)
		}
	}
	// The payload's count wins over the transcript.
	p := stopEvent("last_assistant_message", left, "running_tasks", 0, "transcript_path", writeTranscript(t, prompt, launch("t1", "Bash", true), reply))
	if _, out, _ := announceStop(t, "schema = 1\n", p); sentBack(t, out) != leftReason {
		t.Errorf("running_tasks 0 over a transcript with a running job: stdout %q; want the send-back", out)
	}
}
