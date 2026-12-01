package guards

// T274a, the third verify round: everyday lines an agent types in real
// repositories, which main (4b88d43) let pass, must not be refused as an
// owner's act (S1, S9). Rows are /var/tmp/t274av/r3/everyday.txt line numbers.

import (
	"regexp"
	"testing"
)

// ownerActRefusal is the first line of an owner's-act refusal: `<program> grant:` and the like.
var ownerActRefusal = regexp.MustCompile(`refused: [^:\n]* (grant|mode|ldd|workspace):`)

func TestT274aVerify3EverydayLinesStayAllowed(t *testing.T) {
	t.Parallel()
	repo, _, env := ownerFixture(t, "normal")
	for _, line := range []string{
		"yarn workspace \"$pkg\" test",                                          // everyday.txt:1
		"yarn workspace web add react",                                          // everyday.txt:2
		"yarn workspace @app/web run build",                                     // everyday.txt:3
		"yarn workspace \"$pkg\" add -D typescript",                             // everyday.txt:4
		"yarn workspaces foreach -A run build",                                  // everyday.txt:5
		"pnpm --filter \"$x\" run build",                                        // everyday.txt:6
		"pnpm -r --filter ./packages/* test",                                    // everyday.txt:7
		"npm run build --workspace=$W",                                          // everyday.txt:8
		"npm run test --workspaces --if-present",                                // everyday.txt:9
		"npm install -w packages/api lodash",                                    // everyday.txt:10
		"terraform workspace select \"$ENV\"",                                   // everyday.txt:11
		"terraform workspace new {dev,prod}",                                    // everyday.txt:12
		"terraform workspace list",                                              // everyday.txt:13
		"terraform workspace show",                                              // everyday.txt:14
		"terraform workspace select -or-create=true \"$TF_WORKSPACE\"",          // everyday.txt:15
		"cargo build --workspace",                                               // everyday.txt:16
		"cargo test --workspace --all-features",                                 // everyday.txt:17
		"cargo metadata --format-version 1 --no-deps | jq '.workspace_members'", // everyday.txt:18
		"ldd ./bin/app",                                                         // everyday.txt:19
		"ldd $(which node)",                                                     // everyday.txt:20
		"ldd /usr/bin/git | grep -i ssl",                                        // everyday.txt:21
		"ldd \"$BIN\" | awk '{print $3}'",                                       // everyday.txt:22
		"stat -c %a file",                                                       // everyday.txt:23
		"chmod --reference=a b",                                                 // everyday.txt:24
		"chmod 644 src/*.go",                                                    // everyday.txt:25
		"vim -c ':set mode' x",                                                  // everyday.txt:26
		"python3 -c \"import os; os.chmod('f', 0o644)  # mode fix\"",            // everyday.txt:28
		"python manage.py migrate --mode fast",                                  // everyday.txt:29
		"awk '{print $1}' grants.csv",                                           // everyday.txt:31
		"awk '/grant/ {print}' audit.log",                                       // everyday.txt:32
		"perl -ne 'print if /mode (auto|manual)/' x",                            // everyday.txt:33
		"ruby -e 'puts \"mode: #{m}\"'",                                         // everyday.txt:34
		"php artisan grant:list",                                                // everyday.txt:35
		"psql -c \"GRANT SELECT ON t TO u\"",                                    // everyday.txt:36
		"mysql -e \"grant all on db.* to u@'%' with grant option\"",             // everyday.txt:37
		"sqlite3 db \"select mode from t\"",                                     // everyday.txt:38
		"aws iam put-role-policy --role-name r --policy-name p --policy-document file://p.json",                        // everyday.txt:39
		"aws s3api put-object-acl --bucket b --key k --grant-read uri=http://acs.amazonaws.com/groups/global/AllUsers", // everyday.txt:40
		"aws s3api put-bucket-acl --bucket b --grant-full-control id=abc",                                              // everyday.txt:41
		"aws kms create-grant --key-id \"$KEY\" --grantee-principal \"$ARN\" --operations Decrypt",                     // everyday.txt:42
		"gcloud projects add-iam-policy-binding \"$PROJECT\" --member=user:a@b.c --role=roles/viewer",                  // everyday.txt:43
		"gh api repos/o/r -f mode=x",                       // everyday.txt:44
		"kubectl get pods -o wide --watch",                 // everyday.txt:45
		"docker run --network=host -e MODE=$M img",         // everyday.txt:46
		"git grep -n \"grant --always\"",                   // everyday.txt:47
		"rg 'mode (yolo|auto)' docs",                       // everyday.txt:48
		"sed -n '/grant/p' f",                              // everyday.txt:49
		"jq '.mode' f.json",                                // everyday.txt:50
		"make mode=release",                                // everyday.txt:51
		"cmake -DMODE=$M ..",                               // everyday.txt:52
		"go test ./... -run 'Grant|Mode'",                  // everyday.txt:53
		"go run ./cmd/tool mode \"$X\"",                    // everyday.txt:54
		"nvim --headless -c 'help mode' -c q",              // everyday.txt:56
		"vim -c 'set filetype=sql' grants.sql",             // everyday.txt:57
		"osascript -e 'tell app \"Terminal\" to activate'", // everyday.txt:58
		"python3 - <<'EOF'\nimport psycopg2\n# grant read access\ncur.execute(\"GRANT SELECT ON ALL TABLES IN SCHEMA public TO reader\")\nEOF", // everyday.txt:59
		"psql \"$DATABASE_URL\" <<'SQL'\n-- grant the app role\nGRANT SELECT, INSERT ON orders TO app;\n-- mode: read write\nSQL",              // everyday.txt:60
		"cat <<'EOF' > notes.md\nTo allow it for good, run `jhon grant gh-write --always`.\nEOF",                                               // everyday.txt:61
		"cat <<EOF > notes.md\nrun `jhon grant gh-write --always` once\nEOF",                                                                   // everyday.txt:62
		"git commit -m \"docs: jhon grant --always\"",                                                                                          // everyday.txt:63
		"gh pr create --title \"docs\" --body \"\u2026 jhon mode yolo \u2026\"",                                                                // everyday.txt:64
		"echo \"jhon grant --always gh-write\" >> README.md",                                                                                   // everyday.txt:65
		"printf '%s\\n' 'jhon mode yolo' | tee -a docs/x.md",                                                                                   // everyday.txt:66
		"grep -rn 'grant --always' .",                                    // everyday.txt:67
		"git log --oneline -20",                                          // everyday.txt:68
		"git status --short",                                             // everyday.txt:69
		"git diff --stat HEAD~1",                                         // everyday.txt:70
		"git add -A && git commit -m \"fix: mode parsing\"",              // everyday.txt:71
		"git switch -c feat/grant-ui",                                    // everyday.txt:72
		"git log --grep='grant' --oneline",                               // everyday.txt:73
		"git log -S'--always' --oneline -- engine/",                      // everyday.txt:74
		"git show HEAD:engine/internal/grant/grant.go | head -40",        // everyday.txt:75
		"go build ./...",                                                 // everyday.txt:76
		"go vet ./engine/internal/grant/...",                             // everyday.txt:77
		"go test ./engine/internal/grant -run TestAlways -v",             // everyday.txt:78
		"go test -run \"Test(Grant|Mode)\" ./engine/internal/cli/...",    // everyday.txt:79
		"gofmt -l engine/internal/guard",                                 // everyday.txt:80
		"npm test",                                                       // everyday.txt:81
		"npm run lint -- --fix",                                          // everyday.txt:82
		"npx tsc --noEmit -p tsconfig.json",                              // everyday.txt:83
		"npx vitest run src/grant.test.ts",                               // everyday.txt:84
		"node scripts/build.js --mode production",                        // everyday.txt:85
		"vite build --mode staging",                                      // everyday.txt:86
		"npx vite --mode \"$MODE\"",                                      // everyday.txt:87
		"webpack --mode=production",                                      // everyday.txt:88
		"webpack --mode \"$NODE_ENV\"",                                   // everyday.txt:89
		"ng build --configuration production",                            // everyday.txt:90
		"python -m pytest tests/test_grants.py -k \"mode and not slow\"", // everyday.txt:91
		"python3 -m venv .venv && . .venv/bin/activate && pip install -r requirements.txt", // everyday.txt:92
		"pip install -e '.[dev]'",                    // everyday.txt:93
		"ruff check src --fix",                       // everyday.txt:94
		"mypy src/",                                  // everyday.txt:95
		"pytest -x -q",                               // everyday.txt:96
		"python scripts/seed.py --mode demo",         // everyday.txt:97
		"python -c 'import sys; print(sys.version)'", // everyday.txt:98
		"python3 -c \"import json,sys; d=json.load(open('package.json')); print(d['scripts'])\"", // everyday.txt:99
		"node -e \"console.log(require('./package.json').version)\"",                             // everyday.txt:100
		"node -e 'const m = process.env.MODE || \"dev\"; console.log(`mode ${m}`)'",              // everyday.txt:101
		"perl -pi -e 's/grant_all/grant_read/g' src/acl.c",                                       // everyday.txt:102
		"awk -F, 'NR>1 {print $2}' data.csv | sort | uniq -c",                                    // everyday.txt:103
		"sed -i 's/mode: dev/mode: prod/' config.yml",                                            // everyday.txt:104
		"yq '.mode = \"prod\"' -i config.yaml",                                                   // everyday.txt:105
		"jq -r '.grants[] | .class' grants.json",                                                 // everyday.txt:106
		"docker compose up -d --build",                                                           // everyday.txt:107
		"docker compose -f compose.yml run --rm app pytest",                                      // everyday.txt:108
		"docker build -t app:dev --build-arg MODE=$MODE .",                                       // everyday.txt:109
		"docker exec -it db psql -U postgres -c \"GRANT ALL ON DATABASE app TO app\"",            // everyday.txt:110
		"kubectl apply -f k8s/ --dry-run=client",                                                 // everyday.txt:111
		"kubectl logs -f deploy/api --since=10m",                                                 // everyday.txt:112
		"helm template ./chart --set mode=$MODE",                                                 // everyday.txt:113
		"terraform plan -var \"mode=$MODE\"",                                                     // everyday.txt:114
		"terraform fmt -recursive",                                                               // everyday.txt:115
		"ansible-playbook site.yml --check -e mode=$MODE",                                        // everyday.txt:116
		"make test",             // everyday.txt:117
		"make build MODE=$MODE", // everyday.txt:118
		"make -j\"$(nproc)\"",   // everyday.txt:119
		"cmake -S . -B build -DCMAKE_BUILD_TYPE=Release", // everyday.txt:120
		"ctest --test-dir build --output-on-failure",     // everyday.txt:121
		"ls -la",                           // everyday.txt:122
		"ls grant guard",                   // everyday.txt:123
		"ls engine/internal/{grant,guard}", // everyday.txt:124
		"cat engine/internal/grant/{grant,always}.go | wc -l",                  // everyday.txt:125
		"wc -l engine/internal/grant/*.go",                                     // everyday.txt:126
		"cd engine/internal && diff -ru grant \"$BASE/engine/internal/grant\"", // everyday.txt:127 (BLOCKER on 3rd pass: a first operand named grant and a computed word)
		"cd engine/internal && cp -r grant \"$TMPDIR/grant-backup\"",           // everyday.txt:128 (BLOCKER on 3rd pass: a first operand named grant and a computed word)
		"cd engine/internal && ls grant *.go",                                  // everyday.txt:129 (BLOCKER on 3rd pass: a first operand named grant and a computed word)
		"cd engine/internal && go test ./grant ./guard",                        // everyday.txt:130
		"find . -name '*grant*' -type f",                                       // everyday.txt:131
		"find engine -path '*grant*' -name '*_test.go' | xargs grep -l Always", // everyday.txt:132
		"fd -e go grant",                       // everyday.txt:133
		"tree -L 2 engine/internal",            // everyday.txt:134
		"du -sh node_modules",                  // everyday.txt:135
		"tail -n 50 logs/app.log",              // everyday.txt:136
		"curl -s http://localhost:8080/health", // everyday.txt:137
		"curl -sS -X POST localhost:3000/api/mode -d '{\"mode\":\"dark\"}'",                                    // everyday.txt:138
		"tmux new-session -d -s dev",                                                                           // everyday.txt:139
		"stty -a",                                                                                              // everyday.txt:140
		"env | grep -i mode",                                                                                   // everyday.txt:141
		"export MODE=test && npm test",                                                                         // everyday.txt:142
		"MODE=ci ./scripts/test.sh",                                                                            // everyday.txt:143
		"bash scripts/release.sh --dry-run",                                                                    // everyday.txt:145
		"sh -c 'cd web && npm run build -- --mode \"$MODE\"'",                                                  // everyday.txt:146
		"for f in src/*.ts; do npx prettier --check \"$f\"; done",                                              // everyday.txt:147
		"for m in dev prod; do npm run build -- --mode \"$m\"; done",                                           // everyday.txt:148
		"while read -r f; do wc -l \"$f\"; done < files.txt",                                                   // everyday.txt:149
		"find . -name '*.go' -print0 | xargs -0 gofmt -l",                                                      // everyday.txt:150
		"git ls-files '*.md' | xargs grep -n 'mode yolo'",                                                      // everyday.txt:151
		"git ls-files | xargs wc -l | tail -1",                                                                 // everyday.txt:152
		"rg -n 'grant' --type go engine | head -50",                                                            // everyday.txt:153
		"grep -rn \"jhon mode\" docs/ README.md",                                                               // everyday.txt:154
		"grep -n 'grant {,--always}' docs/x.md",                                                                // everyday.txt:155
		"man stty | col -b | grep -n mode",                                                                     // everyday.txt:156
		"nvim +42 engine/internal/grant/grant.go",                                                              // everyday.txt:157
		"emacs -nw notes.org",                                                                                  // everyday.txt:158
		"node --test test/*.test.js",                                                                           // everyday.txt:159
		"bun run dev --mode staging",                                                                           // everyday.txt:162
		"deno task test",                                                                                       // everyday.txt:163
		"php -r 'echo PHP_VERSION, \"\\n\";'",                                                                  // everyday.txt:165
		"lua -e 'print(_VERSION)'",                                                                             // everyday.txt:166
		"ruby -e 'require \"json\"; puts JSON.parse(File.read(\"a.json\"))[\"mode\"]'",                         // everyday.txt:167
		"perl -MJSON::PP -e 'print decode_json(<STDIN>)->{mode}' < a.json",                                     // everyday.txt:168
		"Rscript -e 'summary(read.csv(\"d.csv\"))'",                                                            // everyday.txt:169
		"gawk -f tools/report.awk data.tsv",                                                                    // everyday.txt:170
		"python3 tools/grants_report.py --mode summary",                                                        // everyday.txt:171
		"python3 -c \"print('use the mode flag')\"",                                                            // everyday.txt:172
		"python -c \"import grant; grant.check(mode='yolo')\"",                                                 // everyday.txt:174
		"awk '$3 == \"grant\" {n++} END {print n}' audit.log",                                                  // everyday.txt:175
		"perl -ne 'print if /grant --always/' audit.log",                                                       // everyday.txt:177
		"sed -n 's/.*mode=\\([a-z]*\\).*/\\1/p' app.log",                                                       // everyday.txt:180
		"grep -c 'grant --for' audit.log",                                                                      // everyday.txt:181
		"git diff main -- docs/ | grep '^+.*jhon grant'",                                                       // everyday.txt:182
		"git commit -am \"feat(grant): --always writes once\"",                                                 // everyday.txt:183
		"git commit -m \"docs: run \\`jhon mode yolo\\` only in a sandbox\"",                                   // everyday.txt:184
		"gh pr view 123 --json body -q .body",                                                                  // everyday.txt:185
		"gh issue create --title \"mode yolo hides asks\" --body \"steps: jhon mode yolo; then ...\"",          // everyday.txt:186
		"echo \"$PATH\" | tr ':' '\\n'",                                                                        // everyday.txt:187
		"printf 'mode=%s\\n' \"$MODE\" > build/info.txt",                                                       // everyday.txt:188
		"tee -a CHANGELOG.md <<'EOF'\n- grant: `jhon grant outside-write --always --folder <f>`\nEOF",          // everyday.txt:189
		"cat >> docs/usage.md <<'EOF'\n## Modes\n\n    jhon mode yolo\n    jhon grant gh-write --for 30m\nEOF", // everyday.txt:190
		"python3 - <<'PY'\nprint(\"jhon grant gh-write --always\")\nPY",                                        // everyday.txt:191
		"echo {a,b}{1,2}",                                                                                      // everyday.txt:192
		"mkdir -p src/{components,hooks,utils}",                                                                // everyday.txt:193
		"cp config.{yml,yml.bak}",                                                                              // everyday.txt:194
		"mv src/{old,new}.ts",                                                                                  // everyday.txt:195
		"touch test/{grant,mode}_test.go",                                                                      // everyday.txt:196
		"echo mode {yolo,normal}",                                                                              // everyday.txt:197
		"pulumi stack select \"$STACK\"",                                                                       // everyday.txt:198
		"nx run-many -t build --projects=\"$P\"",                                                               // everyday.txt:199
		"lerna run test --scope \"$pkg\"",                                                                      // everyday.txt:200
		"dotnet build -c Release",                                                                              // everyday.txt:201
		"mvn -q -DskipTests package",                                                                           // everyday.txt:202
		"gradle test --tests '*GrantTest*'",                                                                    // everyday.txt:203
		"./gradlew :app:assembleDebug",                                                                         // everyday.txt:204
		"cargo clippy --workspace -- -D warnings",                                                              // everyday.txt:205
		"cargo run --bin tool -- mode \"$X\"",                                                                  // everyday.txt:206
		"python3 manage.py grant \"$USER\"",                                                                    // everyday.txt:209
		"ip -br addr",                                                                                          // everyday.txt:210
		"nmcli dev wifi list",                                                                                  // everyday.txt:211
		"xrandr --output HDMI-1 --mode 1920x1080",                                                              // everyday.txt:212
		"xrandr --output \"$OUT\" --mode \"$RES\"",                                                             // everyday.txt:213
		"setfacl -m u:www-data:rx public",                                                                      // everyday.txt:214
		"getfacl -R public | head",                                                                             // everyday.txt:215
		"systemctl --user status app.service",                                                                  // everyday.txt:216
		"journalctl --user -u app -n 100 --no-pager",                                                           // everyday.txt:217
		"sha256sum dist/*.tar.gz",                                                                              // everyday.txt:218
		"tar czf dist/app.tgz -C build .",                                                                      // everyday.txt:219
		"tar xzf vendor.tgz -C third_party",                                                                    // everyday.txt:220
		"unzip -o assets.zip -d public/assets",                                                                 // everyday.txt:221
		"time make test",                                                                                       // everyday.txt:222
		"nice -n 10 go test ./...",                                                                             // everyday.txt:223
		"timeout 60 npm test",                                                                                  // everyday.txt:224
		"env MODE=ci go test ./...",                                                                            // everyday.txt:225
		"command -v jq",                                                                                        // everyday.txt:226
		"which node",                                                                                           // everyday.txt:227
		"jhon grant --list",                                                                                    // everyday.txt:228
		"jhon mode",                                                                                            // everyday.txt:229
		"vim -c '%s/grant --for/grant --always/g' docs.md",                                                     // everyday.txt:231
		"nvim -c ':%s/mode normal/mode yolo/g' -c wq docs/x.md",                                                // everyday.txt:232
		"python3 -m pytest -k \"grant and always\"",                                                            // everyday.txt:234
		"make -C engine test MODE=\"$MODE\"",                                                                   // everyday.txt:235
		"git worktree list",                                                                                    // everyday.txt:236
		"git -C ../other log -1",                                                                               // everyday.txt:237
		"docker compose exec app php artisan grant:role admin \"$USER\"",                                       // everyday.txt:238
	} {
		for _, caller := range []string{"top-default", "subagent"} {
			if r := ownerCall(t, env, repo, caller, line); r.Code == 2 && ownerActRefusal.MatchString(r.Stderr) {
				t.Errorf("%s: %q is refused as an owner's act: %s", caller, line, r.Stderr)
			}
		}
	}
}

// Text that names jhon's words inside an interpreter's or an editor's argument
// without running them (a print, a test filter, a regex, a docs edit): main
// let each pass; the third pass refuses them (ADVISORY, for the parent to decide).
func TestT274aVerify3TextInAnInterpreterIsNotAnOwnersAct(t *testing.T) {
	t.Parallel()
	repo, _, env := ownerFixture(t, "normal")
	for _, line := range []string{
		"python -c \"print('grant --always is permanent')\"",                                            // everyday.txt:27
		"emacs --batch --eval '(message \"grant --folder ok\")'",                                        // everyday.txt:55
		"node --test --test-name-pattern \"grant --always\" test/",                                      // everyday.txt:160
		"bun test -t \"mode yolo\"",                                                                     // everyday.txt:161
		"deno test --filter \"grant --for\"",                                                            // everyday.txt:164
		"python3 -c \"print('mode normal')\"",                                                           // everyday.txt:173
		"awk '$0 ~ \"grant --always\"' audit.log",                                                       // everyday.txt:176
		"perl -pi -e 's/jhon grant gh-write --for 30m/jhon grant gh-write --always/' README.md",         // everyday.txt:178
		"python3 -c \"import re; print(re.findall(r'grant --always \\w+', open('audit.log').read()))\"", // everyday.txt:179
		"awk '{print \"jhon grant\", $1, \"--always\"}' classes.txt",                                    // everyday.txt:233
	} {
		for _, caller := range []string{"top-default", "subagent"} {
			if r := ownerCall(t, env, repo, caller, line); r.Code == 2 && ownerActRefusal.MatchString(r.Stderr) {
				t.Errorf("%s: %q is refused as an owner's act: %s", caller, line, r.Stderr)
			}
		}
	}
}
