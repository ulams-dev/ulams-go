needs: 101340
gate: s=$(date +%s) && port/gates/go.sh auth && e=$(( $(date +%s) - s )) && echo "gate took ${e}s" && [ "$e" -lt 900 ] && [ "$(grep -h '^func Test' api-go/auth/*_test.go | wc -l)" -ge 513 ]
mode: yolo
commit: test(auth): cut the auth test suite run time
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Goal: the `auth` package's tests take 25 to 31 minutes (about 3 seconds per test for 500+ tests). Make `port/gates/go.sh auth` finish in under 15 minutes, gate included, without removing, skipping or weakening a single test or assertion.

Steps
1. Measure first. Run `cd api-go && go test ./auth/ -run '<a dozen tests from different files>' -count=1 -v` and find where the time per test goes (likely: every test boots a fresh app, creates a tenant schema or runs migrations, or hashes passwords at the production bcrypt cost). Write the finding at the top of `port/packages/auth/test-speed.md` before you change code.
2. Fix the biggest cost only, in this order of preference:
   - Build the database and tenant schema once per package in `TestMain` (or a `sync.Once` helper) and isolate each test with a transaction rolled back at the end, or by truncating only the tables it touched.
   - Use the minimum bcrypt cost in tests only (through config, never by changing production defaults).
   - Add `t.Parallel()` only to tests that use their own tenant and touch no package-level state.
3. Work inside `api-go/auth/` test files. Do not change shared helpers in other packages; if the fix needs one, write it in `api-go/auth/` and note in `test-speed.md` that other packages could reuse it.
4. Record before and after timings in `test-speed.md`.

The gate fails if the run takes 15 minutes or more, or if there are fewer than 513 `func Test` functions in `api-go/auth/`.
