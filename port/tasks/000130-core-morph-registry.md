needs: 101099
gate: port/gates/go.sh
mode: yolo
commit: refactor(port): use the core morph registry instead of local copies
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

The pilot packages wrote their own minimal morph alias maps (`api-go/tags/morph.go`, 58 lines; `api-go/bookmarksnotes/morph.go`, 47 lines) because no shared helper existed. `api-go/core/morph.go` now ports `Ulams\Core\Support\MorphMap`: `Register`, `AliasOf`, `AliasOrClass`, `ClassOf`, `Canonical`, `QueryValue`, `Enforce`. Ported packages may now import `core` (see the preamble).

Do:
1. In `tags` and `bookmarksnotes`, register their aliases with `core.Register` during package registration (as the PHP service providers do) and replace every use of the local helpers with the `core` functions. Delete the two local `morph.go` files.
2. Keep behaviour identical: the stored `*_type` values and the class names in JSON responses must not change. The existing tests of both packages must pass unchanged, except for imports.
3. Update `.agents/skills/porting-ulams-package/SKILL.md` (the morph row in section 3) and `port/LARAVEL-GO-NOTES.md` section 13 (the morph-helper open point): packages use `core`'s registry, never a local copy.
4. Mark the two deviations (tags 3, bookmarks_notes 2) as resolved in their `deviations.md`.

Read only: the three `morph.go` files, the `morph` usages in `api-go/tags` and `api-go/bookmarksnotes` (grep), and their `package.go`.
