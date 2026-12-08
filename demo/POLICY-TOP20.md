# Policy cards on the public demo — top 20

What this measures: of the policy cards atlas makes **without an LLM** for the three public demo repositories ([repos.tsv](repos.tsv), pinned commits), how many of the top 20 are business rules a person would sign off. Release bar: at least 15 of 20.

**Result: 19 / 20 business rules (independent judgment r9, 2026-12-01: ✓ 19 · △ 1 · ✗ 0; 16 with the doubtful ones taken out).** This page lists the 20 cards only; the implementer does not judge them. (Judgment notes `0e06f3f`. r8 was also 19 / 20, notes `74345c4`; earlier lists 16 / 20 twice, commits `f6de9dd` and `b7bfbc0`.) The list below is after the follow-up to r9 — only #11's title changed.

Judging rules the judge applies:

- A business rule says what the product allows, refuses or decides: who may do what, what blocks a delete, a limit the business set.
- Input length and format checks do not count (a DTO or form `MinLength(4)`, an email format).
- A defence against an outside service's state, a no-op check, a framework or token check, or a helper's branch does not count.
- The title has to read as the rule.
- A protection or a stop the user meets counts as a business rule (owner, 2026-12-01): a protected demo admin, a repeated task that stops at its run limit or end time.

Conditions:

- `atlas init` on a folder with the three repositories (nest-admin `5b549e5`, vue3-antdv-admin `6a112f4`, saas-starter `6e33e58`), cloned by `fetch.sh` with their history up to those commits.
- LLM provider `none`, workspace language English, a fresh data folder and HOME.
- 143 policy candidates, 68 policy cards.
- Order: score, then the candidate key. `atlas policy <workspace> --list --top 20`, the card list in the UI (Knowledge › All, kind policy, `GET /v1/workspaces/<id>/cards?kind=policy`) and the review board all use this order. Checked [measured]: the API's first 20 and the CLI's 20 are the same cards in the same order.
- **Title** is what the list and the card head show: the card's summary, written from the code alone (`internal/policy/plain_en.go`).

| # | Score | Title (as the UI shows it) | Where | Function |
|---|---|---|---|---|
| 1 | 9.4 | Delete role: refused for the root role (id 1) | nest-admin `src/modules/system/role/role.service.ts` | `RoleService.delete` |
| 2 | 7.2 | Delete role: refused if the role has users | nest-admin `src/modules/system/role/role.controller.ts` | `RoleController.delete` |
| 3 | 6.7 | Delete user: refused for the root user | nest-admin `src/modules/user/user.service.ts` | `UserService.delete` |
| 4 | 5.9 | Demo admin account protected: refused — admin force password reset, deleting the built-in admin, self-service password change for admin | nest-admin `src/modules/user/demo-admin.util.ts` | `assertDemoAdminAccountProtected` |
| 5 | 5.9 | Access check (RBAC): the ADMIN role skips the remaining checks | nest-admin `src/modules/auth/guards/rbac.guard.ts` | `RbacGuard.canActivate` |
| 6 | 5.7 | Invite team member: refused — User is already a member of this team | saas-starter `app/(login)/actions.ts` | `inviteTeamMember` |
| 7 | 5.7 | Invite team member: refused — An invitation has already been sent to this email | saas-starter `app/(login)/actions.ts` | `inviteTeamMember` |
| 8 | 5.7 | Update password: refused — New password must be different from the current password | saas-starter `app/(login)/actions.ts` | `updatePassword` |
| 9 | 5.4 | Retire repeatable task: stops when the configured limit has been consumed or once endTime has passed | nest-admin `src/modules/system/task/task.util.ts` | `shouldRetireRepeatableTask` |
| 10 | 5.2 | Delete menu: refused if the menu has roles | nest-admin `src/modules/system/menu/menu.controller.ts` | `MenuController.delete` |
| 11 | 4.5 | Mailer: refused — maximum five verification codes per day (not enforced: no code writes captcha:*:limit-day or ip:*:send:limit-day) | nest-admin `src/shared/mailer/mailer.service.ts` | `MailerService.checkLimit` |
| 12 | 3.9 | Create user, register: refused if a user with the same username already exists | nest-admin `src/modules/user/user.service.ts` | `UserService.create` |
| 13 | 3.4 | Create folder (net disk), rename: refused if the oss file or dir already exists | nest-admin `src/modules/netdisk/manager/manage.controller.ts` | `NetDiskManageController.mkdir` |
| 14 | 3.2 | Delete department: refused if the department has associated users | nest-admin `src/modules/system/dept/dept.controller.ts` | `DeptController.delete` |
| 15 | 3.2 | Delete department: refused if the department has child departments | nest-admin `src/modules/system/dept/dept.controller.ts` | `DeptController.delete` |
| 16 | 3.2 | Menu: refused if a permission has no parent | nest-admin `src/modules/system/menu/menu.service.ts` | `MenuService.check` |
| 17 | 3.2 | Menu: refused if type is MENU and parent type is MENU | nest-admin `src/modules/system/menu/menu.service.ts` | `MenuService.check` |
| 18 | 3.2 | Menu: refused if type is MENU and the parent menu does not exist | nest-admin `src/modules/system/menu/menu.service.ts` | `MenuService.check` |
| 19 | 3.2 | Kick user (online): refused for the root user or the signed-in user | nest-admin `src/modules/system/online/online.service.ts` | `OnlineService.kickUser` |
| 20 | 2.7 | Sign up: refused if a user with the same email already exists | saas-starter `app/(login)/actions.ts` | `signUp` |

Notes [code reading]:

- **#11 Mailer — the daily limit does not work in this commit.** `checkLimit` reads `captcha:<to>:limit-day` and `ip:<ip>:send:limit-day`, but no code in the repository writes those keys (`log()` writes `…:send:limit-count-day`, and writes back the value it read). And the check is `> LIMIT_TIME`, so even with the keys written a sixth code a day would still pass. The title says the daily limit is not enforced, and why: atlas finds no code that writes either key the check reads, the per-address one and the per-IP one. The `>` is not something atlas reads. The other half of the same function, "too many requests" (one code a minute per address and per IP: `log()` sets `captcha:<to>:limit` and `ip:<ip>:send:limit` for 60 seconds, `mailer.service.ts:33-34`), works; it no longer fits in the title's 140 characters, and is dropped rather than cut.
- **#10 Delete menu — the helper does not check what the title says.** `MenuController.delete` refuses when `checkRoleByMenuId(id)` is true, and that is the rule the title reads. But the helper (`menu.service.ts:250-258`) looks up `menuRepository.findOne({ where: { roles: { id } } })`: the menu's id is used as a role's id. So it answers "is there a menu tied to the role whose id equals this menu's id", not "does this menu have roles" — a menu with roles can be deleted, and a menu with none can be refused. The role-side helper (`checkUserByRoleId`, `role.service.ts:172-180`) compares the right ids. This is the demo repository's bug, not a misreading; atlas reads the controller's intent and does not look inside the helper's query, so the card does not say it. The r9 judge marked this card △.
- **#1** refuses with `throw new Error(...)`, so the API answers HTTP 500 rather than a 4xx; the rule itself holds. This is the demo repository's code, not atlas.
- **#4 Demo admin** is on only when `DEMO_MODE` or `IS_DEMO` is set (`demo-admin.util.ts:31`, environment settings). What it blocks comes from the repository's own tests of that message: an admin's force password reset, deleting the built-in admin, the admin's own password change.
- **#17 Menu** — `MenuType` is `MENU_GROUP = 0, MENU = 1, PERMISSION = 2` (`menu.dto.ts`); the check sits inside `if (dto.type === 1 && dto.parentId)` and refuses only when the parent is a MENU (`parent.type === 1`, `menu.service.ts:111`), so the rule is "a menu cannot sit under a menu". The error code (`ILLEGAL_OPERATION_DIRECTORY_PARENT`) says only that it is wrong; the title reads the two checks with the enum's names instead.

What changed with the full-history demo fetch (2026-12-01, R4-U2):

- **`fetch.sh` takes the history, not one commit.** A depth-1 clone made its one commit look like it added every file, so every file had one change in the last 365 days (and a `fix:` commit made every file a hotfix). The policy score counts recent changes, so the scores moved: **the same 20 cards are the top 20** [measured, two runs, the same both times], in a different order — #4–#8 and #9–#10 swapped places, and scores fell by 0–0.5. 143 candidates and 68 cards, as before. The judgment above is per card, so it still holds; the numbers in the notes are the new ranks.

What changed after the independent judgment r9 (19 / 20):

- **A limit nobody writes names every such key.** When the same refusal reason reads more than one key no code writes (per address and per IP), the title names them all, up to three: "(not enforced: no code writes captcha:*:limit-day or ip:*:send:limit-day)". #11.
- **Other reasons that do not fit are dropped, not cut.** A title is at most 140 characters; when the other refusal reasons of a card would pass that, they are left out instead of cutting the title mid-word ("…; too ma…").
- Regression check [measured], same conditions, against main `3ea569f`: of all 68 demo cards only #11's title changed, no card moved (143 candidates, 68 cards on both); of umami's (`dbb8d606`) 154 policy cards none changed.

What changed after the independent judgment r8 (19 / 20):

- **A limit nobody writes says it is not enforced.** A refusal records the key-value store key its value was read from (`const n = await this.redis.get(`captcha:${to}:limit-day`)`, as `captcha:*:limit-day`). When no code in the same repository names that key except reads of it (a write, a delete or a constant it is built from would count), nothing ever stores the count, and the title adds "(not enforced: no code writes captcha:*:limit-day)". #11.
- **A guard's early yes says what it skips**: `if (roles.includes(Roles.ADMIN)) return true` in `canActivate` reads "the ADMIN role skips the remaining checks"; another early yes reads "skips the remaining checks if …". #8.
- **A refusal says for which kind it holds.** When a refusal's own check or the `if` it sits in compares a numeric enum the subject names (`dto.type === 1` → `MenuType.MENU`), the title adds that check: "refused if type is MENU and the parent menu does not exist". It is left out when the reason is already about that kind ("a permission has no parent" under `type === PERMISSION`). #18.
- Regression check [measured], same conditions, against main `a9cac19`, both after the policy step ran again with the full git history (a separate fix: `init` could score before the last repository's history was in): of all 62 demo cards only #8, #11 and #18 changed titles, no card moved; of umami's (`dbb8d606`) 50 cards none changed.

What changed after the second independent judgment of 2026-12-01 (16 / 20, r7):

- **A check under another check reads both.** A refusal records the `if` it sits in; when its error code says only that the request is wrong (`ILLEGAL_…`, `INVALID_…`), the title reads the two checks, numbers named by the subject's numeric enum (`MenuService` + `type === 1` → `MenuType.MENU`) and bare presence parts left out: "refused if type is MENU and parent type is MENU".
- **"Already exists" says what is the same.** A refusal records the lookup it checks (`findOneBy({ username })`, `where(eq(users.email, email))`): "refused if a user with the same username already exists", "… with the same email …".
- **The tests say what a protection blocks.** A refusal whose message is a constant takes the tests of that constant; when two or more of them say "rejects …" about the check's own words, the title lists what they reject (up to three, the shortest).
- **A card with several refusal reasons names them**: "maximum five verification codes per day; too many requests".
- Regression check on umami (`dbb8d606`, same conditions, against main): the top 80 is the same cards with the same titles in the same order.

What changed after the independent judgment of 2026-12-01 (16 / 20, r6):

- **One refusal reason, one card.** A function that refuses for two different reasons (a department with users, a department with child departments; already a member, already invited) now makes a card per reason. The first reason keeps the checks that state none; the same reason twice in one function stays one card. The four DTO length checks that held #17–#20 fall below the rules.
- **Titles drop function names a reader does not need.** A check function reads as its subject (`MenuService.check` → "Menu", `MailerService.checkLimit` → "Mailer"); a short command reads as words (`mkdir` → "Create folder").
- **An error code that names a state reads as the condition**: `DEPARTMENT_HAS_CHILD_DEPARTMENTS` → "refused if the department has child departments", `SYSTEM_USER_EXISTS` → "refused if the system user already exists", `PERMISSION_REQUIRES_PARENT` → "refused if a permission has no parent", `PARENT_MENU_NOT_FOUND` → "refused if the parent menu does not exist".
- **Every place a rule is checked shows in the title**: the same refusal in `create` and `register`, or `mkdir` and `rename`, reads "Create user, register: …" (up to three; route handler names like `POST` are left out).
- **Branches with the same result tested the same way join**: "stops when the configured limit has been consumed or once endTime has passed".

Earlier, after the judgment of 2026-12-01 (13 / 20, r5):

- **Technical branches rank below the rules (−3, and no decision or message points).** A candidate whose rule signals are all of these: a check of an outside service's object (Stripe and the like, by path or name), a check in an auth guard that compares no role, permission or named constant (a route uid against the token uid, a token version), a check of decorator metadata, or a no-op compare of two fields of one object.
- **Reusable validator files** (`*.constraint.ts`, `*.validator.ts`, `*.pipe.ts`) rank like form validators (−2).
- **A DTO bound named by a constant is still an input check** (−3). Its title shows the value from the constant's own file: `at most NETDISK_HANDLE_MAX_ITEM (1000) items`.
- **"Already there" checks are rules, not missing data.** `if (!isEmpty(exists)) throw …_EXISTS`, `if (result) throw …_EXIST`, `if (limit) throw TOO_MANY_REQUESTS`: a name taken or a send too soon.
- **A password rule is not a password match.** `currentPassword === newPassword` with "must be different" is kept; comparing a password with its hash is still dropped.
- **Titles say who and why.**
  - A vague reason ("Failed to create user. Please try again", `NOT_ALLOWED_TO_LOGOUT_USER`) gives way to the condition.
  - A check of who a record is reads as "for the root role (id 1)", "for the root user or the signed-in user".
  - A guard's early yes reads "always allowed".
  - A yes/no call reads as a sentence ("demo admin protection is enabled and the user is …").
  - Among a function's checks, the one with a limit leads when the lead has no message of its own.
- **One order everywhere.** Ties sorted by `updated_at` in the card list and by candidate order in the CLI; both now use score, then the candidate key.

No rule names a card of this demo; every rule is general. Regression check of the r6 changes on another public repository (umami `dbb8d606`, same conditions, against the list before them): 18 of the top 20 are the same cards with the same titles. "2FA is not enabled" (a second refusal in the same handler) came in as its own card at #12, "GET: allows a team member when the team is current" moved from #20 to #21, and "2FA not enabled for this user" scores 8.6 instead of 9.0 (its second reason left it) but keeps #2.

Reproduce (an isolated data folder and HOME; nothing is sent out):

```sh
DEMO_DIR=/tmp/atlas-demo demo/fetch.sh     # the three repositories at the pinned commits → /tmp/atlas-demo/repos
export HOME=$(mktemp -d) ATLAS_LLM_PROVIDER=none ATLAS_LANG=en
atlas --data-dir /tmp/atlas-demo/data init /tmp/atlas-demo/repos --name demo --no-open
atlas --data-dir /tmp/atlas-demo/data policy demo --list --top 20
```
