# Fizzy (37signals): feature catalog

Researched 2026-11-30 from primary sources only: fizzy.do, help.fizzy.do, the
`basecamp/fizzy` repo and its sibling repos, 37signals/founder posts, the app
stores, and Wayback Machine captures of fizzy.do.

**Citation conventions**

- Repo paths such as `app/models/entropy.rb#L3` resolve against
  `https://github.com/basecamp/fizzy/blob/d2e0be327a2b45fdc524ef88e50355b0bafb5374/`
  (main at 2026-11-30, commit `d2e0be3`).
- `H/<n>/<slug>` means `https://help.fizzy.do/3/fizzy-help-guide/<n>/<slug>`.
- **[code-only]** means the repo shows the feature but fizzy.do and the help guide
  don't mention it.

## Summary

Fizzy is 37signals' kanban tracker for "bugs, issues, ideas, small projects". It
launched on 2 Dec 2025 and is a Rails 8 app (Hotwire, Lexxy editor). The model is:
**accounts → boards → columns → cards**. Cards carry steps, tags, assignees,
comments, reactions ("boosts"), attachments, a header image, golden status, pins and
watchers.

Its signature mechanics:

- Every board has three fixed lanes: **Maybe?** (triage inbox), **Not Now** and
  **Done**. Custom, colored columns sit between them.
- **Auto close** (internally "entropy") moves cards nobody touches to Not Now after a
  per-account or per-board period: 3, 7, 11, 30, 90 or 365 days.
- **Bubbles** warn about cards that are about to close or have stalled.
- **Golden tickets** float a card to the top of its column. Cards can't be reordered
  by hand inside a column.

Around the core:

- Search, filters and saved "custom views".
- A day-by-day activity timeline.
- Notifications: an in-app stack, bundled email, web push and native push.
- Per-board access and watching, and public read-only boards.
- A REST API with personal access tokens, an OAuth 2.1 server, per-board webhooks,
  a hosted MCP server (79 tools), an official CLI and a 6-language SDK.
- Fizzy-to-Fizzy export and import, a PWA with offline caching, and native iOS and
  Android apps.

**Pricing.** At launch it was 1,000 cards free, then $20/month for unlimited cards
and users. On 2026-03-17 it became **entirely free**, with a 1 GB storage cap on the
hosted service.

**AI.** There are no built-in AI features. Fizzy connects to outside assistants over
MCP instead.

**Self-hosting.** The source is under the O'Saasy license (MIT plus a no-competing-SaaS
clause). It runs from a single Docker container on SQLite, MySQL is optional, and it
deploys via ONCE, Docker or Kamal.

---

## 1. Launch, pricing and limits

| Item | Detail | Source |
|---|---|---|
| Launch | Announced 2 Dec 2025 on X. Blog posts are dated 3 Dec 2025 | https://x.com/jasonfried/status/1995886683028685291 ; https://world.hey.com/jason/introducing-fizzy-our-newest-product-83a4144f |
| Positioning | "Kanban as it should be. Not as it has been." For bugs, issues, ideas and small projects | https://fizzy.do ; repo description (`gh repo view basecamp/fizzy`) |
| Launch pricing | "Everyone gets 1000 cards for free. Beyond that ... $20/month for unlimited cards and unlimited users. One price ... No tiers" | https://world.hey.com/jason/introducing-fizzy-our-newest-product-83a4144f ; https://world.hey.com/dhh/fizzy-is-our-fun-modern-take-on-kanban-and-we-made-it-open-source-54ac41b6 |
| Launch storage | "1GB storage included w/ the 1000 free cards, 5GB on the paid plan. Additional storage can be purchased in 50GB increments." | https://web.archive.org/web/20251202170723/https://fizzy.do/ |
| Launch card counting | Deleted cards still counted against the 1,000, because card numbers only increase | Same Wayback capture (FAQ) |
| Launch plans in code | `free_v1` (card limit 1000, 1 GB) and `monthly_v1` "Unlimited" ($20, no card limit, 5 GB), billed through Stripe | https://github.com/basecamp/fizzy-saas/blob/01e831039b33555fcb3daaa9cc17f7ef9add7051/app/models/plan.rb#L2-L5 |
| Made free | Commit "Remove payment/subscription system and card/storage limits" (2026-03-17), then "Add 1GB storage limit with self-host notice for SaaS". Jason Fried announced it on X on 2026-03-23: "we just made Fizzy completely free" | https://github.com/basecamp/fizzy/commit/964915bc665b4a8be86303200a5f643d1b41cdb2 ; https://github.com/basecamp/fizzy/commit/a761d809aef1763fa9e595f5cdd23fa7d6f1aae9 ; https://x.com/jasonfried/status/2036177960005410957 |
| Current pricing | "Yes, Fizzy is entirely free. It's fully subsidized by Basecamp and HEY ... We do limit file space usage to 1 GB" | https://fizzy.do (FAQ) |
| Storage limit enforcement | `DEFAULT_STORAGE_LIMIT = 1.gigabyte`. A warning appears within 500 MB of the limit. Past it, new cards and comments are blocked with a "Self-host Fizzy for unlimited storage" notice. Staff can grant per-account exceptions | `saas/app/models/account/storage_limited.rb#L4-L5` ; `saas/app/views/cards/container/footer/saas/_storage_limit_exceeded.html.erb#L3-L5` |
| Remaining plan | A single `FreeV1` subscription, price 0 | `saas/app/models/subscription.rb#L2-L12` |
| Self-hosting cost | "100% free to run yourself" | `H/75/open-source` |
| Other limits | Up to 100 assignees per card (`Assignment::LIMIT`) [code-only]. Reactions are capped at 16 characters. `GET /my/pins` returns at most 100 cards, and the pin tray shows 20 [code-only] | `app/models/assignment.rb#L2` ; `docs/api/sections/reactions.md#L5` ; `docs/api/sections/pins.md#L23` ; `app/controllers/my/pins_controller.rb#L12-L13` |
| Changelog | No changelog page on fizzy.do (`/changelog` returns 404). GitHub releases are auto-generated per deploy (tags `fizzy@<sha>`) | https://github.com/basecamp/fizzy/releases |

## 2. Core model

### Accounts and identities

- **Identity vs. user.** An identity (one email) can belong to many accounts and has a
  separate user in each. The Fizzy menu shows an Accounts switcher when there is more
  than one. `GET /my/identity` lists them. Sources: `H/42/the-fizzy-menu` ;
  `docs/api/sections/identity.md#L5`.
- **Account settings** (admins): account name, people, auto close, export, cancel.
  Everyone can invite. Source: `H/60/account-settings`.
- **Sequential card numbers per account.** Cards are addressed as `/cards/<number>`, and
  the number comes from an account counter. Source: `app/models/card.rb#L26`,
  `#L109-L111`.
- **Onboarding "Playground" board** [code-only]. New accounts are seeded with tutorial
  cards (orientation video, passkey setup, invite link, Home, "Assigned to me", Fizzy
  menu). Source: `app/models/account/seeder.rb#L25-L27`.
- **Legacy "collections".** Boards used to be called collections. Old
  `/collections/...` URLs redirect [code-only]. Source: `config/routes.rb#L280-L284`.

### Boards

- **Create a board** from the menu, Home, or the `B` key. Sources: `H/45/adding-viewing` ;
  `docs/api/sections/boards.md#L68`.
- **Board settings** (gear icon): who has access, auto close, public link, delete.
  Everyone can see them. Admins and the board's creator can change them. Sources:
  `H/46/board-settings` ; `app/models/user/role.rb#L29-L31`.
- **Access modes**: "Everyone" (`all_access`) or selected people. Sources:
  `H/61/people-permissions` ; `docs/api/sections/boards.md#L98`.
- **Public description**: a rich-text note shown on the published board. Source:
  `app/views/boards/edit/_publication.html.erb` ; `docs/api/sections/boards.md#L68`.
- **Delete a board**: admins and the board's creator only. Deletion is permanent ("Fizzy
  has no trash"). Sources: `docs/api/sections/boards.md#L157` ; https://fizzy.do/ai.

### Columns

- **Built-in lanes.** Boards start with NOT NOW, MAYBE? and DONE. These can't be renamed.
  Sources: `H/56/adding-a-new-column` ; `H/70/faq`.
- **Custom columns.** Use the `+` right of DONE, then a name and a color. You can edit,
  move or delete them. Deleting a column sends its cards back to MAYBE?. Sources:
  `H/56/adding-a-new-column` ; `H/58/editing-moving-deleting` ;
  `app/models/column.rb#L6`.
- **Nine column colors.** Blue (default), Gray, Tan, Yellow, Lime, Aqua, Violet, Purple
  and Pink. A card takes its column's color. Sources: `docs/api/sections/columns.md#L128` ;
  `app/models/card/colored.rb` ; `app/models/color.rb#L28`.
- **Reorder columns** with move left/right (`/columns/:id/left_position` and
  `right_position`). Source: `config/routes.rb#L80-L83`.
- **Expand or collapse a column**, and a "grid" view that shows every card in it.
  Sources: `H/57/viewing-cards` ; `app/views/boards/show/menu/_maximize.html.erb`.

### Cards

- **Create a card** with the "Add a card" button or the `C` key. In the web UI a card
  starts as a **draft** and is then **published**. "Save and create another" is
  `Cmd/Ctrl+Shift+Enter`. Sources: `H/48/adding-assigning` ;
  `app/controllers/cards_controller.rb#L20` ;
  `app/controllers/cards/publishes_controller.rb#L9` ; `H/69/keyboard-shortcuts`.
- **Statuses** `drafted` and `published`. You can't comment on a draft. The API creates
  cards as published by default. Sources: `app/models/card/statuses.rb` ;
  `app/models/card/commentable.rb#L8-L9` ; `docs/api/sections/cards.md#L158`.
- **Edit** by clicking the title, the Edit button, or `E`. Save with `Cmd/Ctrl+Enter`.
  Source: `H/49/tagging-editing`.
- **Title-change history.** Changes are recorded as `card_title_changed` events. Source:
  `docs/api/sections/activities.md`.
- **Header or background image** (photo icon). It can be removed. Sources:
  `H/53/adding-a-background` ; `docs/api/sections/cards.md#L222`.
- **Move a card to another board** with the board banner, or
  `PUT /cards/:n/board`. The card lands in MAYBE? on the new board. When an admin does
  this, assignees are granted access to the private target board. Sources:
  `H/50/moving-prioritizing` ; `app/models/card.rb#L91-L98`.
- **Delete a card**: its creator or an admin only. Deletion is permanent. Sources:
  `H/52/closing-deleting` ; `app/models/user/role.rb#L33-L35`.
- **Mark a card read or unread.** This clears or restores its notification. Sources:
  `config/routes.rb#L113` ; `app/models/card/readable.rb`.
- **Backdated imports via the API.** `created_at` and `last_active_at` can be
  overridden when creating cards or comments. Source: `docs/api/sections/cards.md#L158`.

### Steps (checklists)

- **Add a step** with "Add a step...", then Return. You can edit, check off or delete a
  step. Steps can't be reordered. Sources: `H/48/adding-assigning` ;
  `H/49/tagging-editing` ; `H/70/faq`.
- **API**: create, read, update and delete steps with `content` and `completed`. Source:
  `docs/api/sections/steps.md`.

### Tags

- **Add a tag** with the tag icon or `T`. Tags are account-wide, so the menu's Tags
  section lists cards with that tag across all boards. Source: `H/49/tagging-editing`.
- **No tag management.** Tags can't be edited or deleted. Unused tags are deleted
  automatically every day at 04:02. Sources: `H/70/faq` ; `config/recurring.yml#L13-L15`
  ; `app/models/tag.rb#L12`.
- **Normalized titles.** Tags are stored lowercase, and a leading `#` is stripped.
  Tagging toggles, and creates the tag if it doesn't exist. Sources:
  `app/models/tag.rb#L8-L9` ; `docs/api/sections/cards.md#L294`.

### Assignees

- **Assign people** with "Add a person", `A` (choose assignees) or `M` (assign to me).
  Sources: `H/48/adding-assigning` ; `H/69/keyboard-shortcuts`.
- **Multiple assignees.** Assignment toggles. The assigner is recorded, and an assignee
  automatically watches the card. Sources: `app/models/card/assignable.rb#L13-L31` ;
  `docs/api/sections/cards.md#L306`.
- **No auto-assignment** "at the moment". Source: `H/70/faq`.

### Comments and rich text

- **Rich-text comments.** Comments are listed oldest first. Only the author can edit or
  delete one. Commenting makes you a watcher of the card. Sources:
  `docs/api/sections/comments.md` ; `app/models/comment.rb#L26`.
- **Lexxy editor** (37signals' Lexical-based Action Text editor; Fizzy pins `lexxy
  1.0.4`). Sources: `Gemfile` ; https://dev.37signals.com/lexxy-1-0/.
- **@mentions of people** in descriptions and comments. On a private board the picker
  only offers people with access. Mentions notify. Sources:
  `app/helpers/rich_text_helper.rb#L3-L7` ; `H/64/notifications`.
- **`#` card references.** Type `#` to pick a card by number or title, which inserts a
  link. Sources: `H/83/mentioning-cards` ; `app/helpers/rich_text_helper.rb#L11`.
- **File attachments in rich text** through direct upload (`attachable_sgid`). Source:
  `docs/api/sections/rich_text.md`.
- **Code blocks with syntax highlighting**, a language picker, and **Mermaid diagrams**
  rendered from code blocks [code-only]. Sources:
  `app/javascript/initializers/lexxy_mermaid.js` ;
  `app/javascript/helpers/mermaid_helpers.js` ;
  `app/javascript/controllers/syntax_highlight_controller.js`.
- **Markdown paste and markdown shortcuts** (a Lexxy feature, with a Fizzy paste hook)
  [code-only]. Sources: `app/javascript/initializers/lexxy_markdown_paste.js` ;
  https://dev.37signals.com/lexxy-1-0/.
- **System comments** [code-only]. Card events write timeline comments by the system
  user, for example "Moved to “Not Now” due to inactivity" or "changed the title from …
  to …". Source: `app/models/card/eventable/system_commenter.rb#L10-L35`.

### Reactions ("boosts")

- **Reactions on cards and comments.** Each is free text or emoji, at most 16
  characters. You can only remove your own. Sources: `docs/api/sections/reactions.md#L5`,
  `#L64` ; `app/javascript/controllers/reaction_emoji_controller.js`.
- **Reactions count as activity.** Adding one bumps the card's last-activity time, which
  resets the auto-close countdown [code-only]. Source: `app/models/reaction.rb#L8`.

### Golden tickets, pins, watching

- **Golden Ticket.** The ticket icon or `Shift+G` turns a card gold and floats it to the
  top of its column. This is the only way to prioritize, because cards can't be moved
  up or down within a column; columns sort by latest activity with golden cards first.
  Sources: `H/50/moving-prioritizing` ; `H/70/faq` ;
  `app/controllers/boards/columns_controller.rb#L14`.
- **Pin.** The pin icon or `Shift+P` adds the card to a per-user "Pin stack" at the
  bottom-left of every page. Sources: `H/51/watching-pinning` ;
  `docs/api/sections/pins.md`.
- **Watch a card.** The notify icon or `Shift+N` subscribes you to its activity. A
  card's creator watches it automatically. Sources: `H/51/watching-pinning` ;
  `app/models/card/watchable.rb#L8`.

## 3. Workflow

| Feature | Description | Source |
|---|---|---|
| Maybe? (triage) | New cards land in MAYBE? (internally the "stream" or `awaiting_triage`). From there you decide to work on a card or send it to NOT NOW | `H/56/adding-a-new-column` ; `app/models/card/triageable.rb#L7` |
| Triage into a column | Drag and drop, or pick a column on the open card. The API offers `POST /cards/:n/triage` and `DELETE` to send a card back to Maybe? | `H/50/moving-prioritizing` ; `docs/api/sections/cards.md#L274-L286` |
| Not Now | Parks a card. The shortcut on a board is `[`. Not Now clears the card's column and reopens it if it was closed. Triaging the card resumes it | `docs/api/sections/cards.md#L246` ; `app/models/card/postponable.rb#L31-L46` ; `H/69/keyboard-shortcuts` |
| Done (close) | Drag to DONE, click "Mark as done", or press `D` (`]` on a board). Reopen by dragging the card out or clicking "Undo" | `H/52/closing-deleting` |
| Auto close (entropy) | Cards with no updates, comments or moves for N days go to Not Now automatically. The default is 30 days | `H/62/auto-close` ; `app/views/boards/edit/_auto_close.html.erb#L4` |
| Auto close settings | Account default (admins) plus a per-board override (admins or the board's creator), set on a dial: 3, 7, 30, 90, 365 or 11 days. The 11 is a "goes to 11" option [code-only] | `H/62/auto-close` ; `app/models/entropy.rb#L2-L3` ; `docs/api/sections/account.md#L71-L99` |
| What resets the timer | Any activity: comments, assignee changes, moves between columns or boards. Reactions count too [code-only] | `H/62/auto-close` ; `app/models/reaction.rb#L8` |
| Auto close sweep | Runs hourly at :50. Each card moved is recorded as `card_auto_postponed` by the system user | `config/recurring.yml#L10-L12` ; `app/models/card/entropic.rb#L24-L41` |
| "Closes in N days" bubble | A bubble appears in the last 25% of the period (for example, 7 days before a 30-day auto close). The column header also shows a bubble | `app/models/card/entropy.rb#L21-L23` ; `app/helpers/entropy_helper.rb#L2-L7` ; `H/62/auto-close` |
| Stalled detection | [code-only] An "activity spike" (3 or more comments from 2 or more people within a third of the period, or a fresh assignment or reopen) followed by 14 days of quiet marks a card as stalled. A "Stalled for N days" bubble shows on the card | `app/models/card/activity_spike/detector.rb#L19-L38` ; `app/models/card/stallable.rb#L4-L10` ; `app/helpers/entropy_helper.rb#L10-L18` |
| Stamps | Done and Not Now cards carry a dated stamp ("Done Nov 30, 2026 by …", or "Not Now …"); the site's "Stamps tell you who filed what when". When the system did the move, the stamp looks different | https://fizzy.do ; `app/views/cards/display/common/_stamp.html.erb` |
| Workflow events | `card_published`, `triaged`, `sent_back_to_triage`, `postponed`, `auto_postponed`, `closed`, `reopened`, `assigned`, `unassigned`, `board_changed`, `title_changed`, plus `comment_created` | `docs/api/sections/activities.md` |
| No templates | No board or card templates; "all boards and cards are created from scratch" | `H/70/faq` |

## 4. Search and filters

- **Search.** Press `K`, or use Search in the bottom bar. Search is full text over card
  titles, descriptions and comments, and covers only boards you can access. Sources:
  `H/43/searching` ; `app/models/card.rb#L17` ; `app/models/comment.rb#L11`.
- **Result highlighting** with 20-word snippets [code-only]. Source:
  `app/models/user/searcher.rb#L9-L18`.
- **Jump to a card by number.** A query that is exactly a card number opens that card
  [code-only]. Source: `app/controllers/searches_controller.rb#L16`.
- **Quoted phrases.** Unbalanced quotes are dropped, and hyphenated or joined words are
  auto-quoted [code-only]. Source: `app/models/search/query.rb#L27-L28`.
- **Rate limits** on search and card listing [code-only]. Source:
  `app/controllers/searches_controller.rb#L4`.
- **Search backends.** SQLite FTS through `rails-active_search` in open-source mode; a
  sharded MySQL adapter in SaaS [code-only]. Sources: `config/search.rb` ; `Gemfile`.
- **Board filters.** Use the filter icon or `F`. Filters cover:
  - Status: Open (default), Done, Not Now, Stalled, Closing soon, Golden.
  - Added by.
  - Assigned to, or unassigned.
  - Closed by.
  - Boards, tags and columns.
  - Created or closed date windows: today, yesterday, this or last week, month or year.
  - Search terms.
  - Sort: latest activity, newest or oldest.

  Sources: `H/54/filters` ; `app/models/filter.rb#L19-L41` ;
  `app/models/filter/fields.rb#L4-L29` ; `docs/api/sections/cards.md#L5-L27`.
- **Custom views (saved filters)** [code-only]. "Save custom view" stores a filter
  combination per user, listed under "Custom views" in the Fizzy menu. Sources:
  `app/views/filters/_filter_toggle.html.erb#L10` ; `app/views/my/menus/_custom_views.html.erb#L1-L6`
  ; `app/controllers/filters_controller.rb#L5`.
- **Built-in views.** "Assigned to me" (`2`) and "Added by me" (`3`). A menu section
  holds Golden cards, Stalled cards, Cards closing soon, Added today and Done today.
  Sources: `H/69/keyboard-shortcuts` ; `app/views/my/menus/_shortcuts.html.erb#L2-L6`.
- **Jump bar.** The Fizzy menu (`J`, `Cmd/Ctrl+J`) filters boards, tags, people,
  settings and accounts as you type. Sources: `H/42/the-fizzy-menu` ;
  `H/45/adding-viewing`.

## 5. Activity and timeline views

| Feature | Description | Source |
|---|---|---|
| Home (Activity) | The landing page. Shows what was added, updated and closed, newest first, in real time, with gaps where nothing happened. Filter by board (one or several) and by person | `H/41/home` |
| Day timeline columns | Each day shows three columns: **Added**, **Updated**, **Done** [column names are code-only] | `app/models/user/day_timeline.rb#L32-L42` |
| Per-person activity | A user's profile shows "what you've been up to". The API offers `/users/:id/events` | `H/63/my-profile` ; `config/routes.rb#L34` |
| Card timeline | Comments interleaved with system comments for each event | `app/models/card/eventable/system_commenter.rb` |
| Activities API | `GET /activities` with `creator_ids[]` and `board_ids[]`. It's a feed, not an immutable audit log | `docs/api/sections/activities.md#L5` |
| Real-time updates | Boards, cards and pins update live through Turbo Streams over Action Cable (Solid Cable) [code-only] | `app/models/board/broadcastable.rb` ; `app/models/card/broadcastable.rb` ; `Gemfile` (`solid_cable`) |

## 6. Notifications

| Feature | Description | Source |
|---|---|---|
| Triggers | Being assigned, @mentioned, a comment on a card you watch | `H/64/notifications` |
| Board watching | Per board, "Watch this" or "Stop watching" (`watching` vs `access_only`). Board watchers are notified of new cards and other card events. The board shows a "Watching for new cards" avatar list | `app/models/access.rb#L6` ; `app/helpers/accesses_helper.rb#L34-L45` ; `app/models/notifier/card_event_notifier.rb#L6-L16` ; `H/65/notification-settings` |
| One notification per card | Further activity bumps an unread count on the card's single notification instead of stacking new ones [code-only] | `app/models/notifier.rb#L19-L30` |
| System actions are silent | Events by the system user (for example auto close) don't notify [code-only] | `app/models/notifier.rb#L45-L46` |
| Notification stack | Bottom-right of every page, "fans open". It links to settings, read items, and "clear". "See older items" opens all notifications. Items can be marked unread | `H/64/notifications` ; https://fizzy.do |
| API | List (unread first), read, unread, bulk read all, tray | `docs/api/sections/notifications.md` ; `config/routes.rb#L138-L147` |
| Email bundling | `never`, `every_few_hours` (4 h, the default), `daily`, `weekly`. Bundles are sent by a job every 30 minutes. Times appear in the user's time zone | `app/models/user/settings.rb#L5-L21` ; `config/recurring.yml#L5-L7` ; `docs/api/sections/identity.md#L48` |
| Unsubscribe | One-click unsubscribe route for email | `config/routes.rb#L135` |
| Web push | Browser push via VAPID keys and a service worker. Settings include per-browser "Not receiving notifications?" troubleshooting steps | `H/65/notification-settings` ; `app/views/pwa/service_worker.js.erb#L94-L110` ; `docs/docker-deployment.md#L112` |
| Native push | APNs and FCM in the hosted SaaS, with a devices list in notification settings [code-only] | `saas/app/models/notification/push_target/native.rb` ; `saas/config/push.yml` ; `saas/app/views/notifications/settings/_native_devices.html.erb` |

## 7. Collaboration, roles and permissions

| Feature | Description | Source |
|---|---|---|
| Roles | `owner`, `admin`, `member`, plus an internal `system` user. Admins can change anyone but the owner | `app/models/user/role.rb#L5-L23` |
| Admin powers | Change the account name, manage people, set auto close and board settings, export, cancel, manage webhooks. "Crown" icon to promote someone | `H/61/people-permissions` ; `H/60/account-settings` ; `docs/api/sections/webhooks.md#L3` |
| Board administration | Account admins **or the board's creator** can change a board's settings or delete it | `app/models/user/role.rb#L29-L31` ; `H/62/auto-close` |
| Card administration | Admins or the card's creator can delete a card | `app/models/user/role.rb#L33-L35` |
| Per-board access | "Everyone" toggle, or pick people. Removing access cleans up that person's pins, watches and assignments | `H/61/people-permissions` ; `app/models/card/accessible.rb#L12-L17` |
| Board accesses list | Any board member can see who has access and their involvement | `docs/api/sections/boards.md#L165-L169` |
| Invites (join link) | Anyone can invite with "+ Invite people", which shares a join link or QR code. Admins can set a usage limit or regenerate the code (12 characters in the form `xxxx-xxxx-xxxx`) | `H/61/people-permissions` ; `app/views/account/join_codes/show.html.erb` ; `app/models/account/join_code.rb#L2-L7` ; `docs/api/sections/account.md#L21-L63` |
| Remove people | Admins deactivate people with the "minus" icon. The only owner can't be deactivated | `H/61/people-permissions` ; `docs/api/sections/users.md#L144` |
| Ownership transfer | Change the owner's email to the new owner's address, then verify | `H/82/transferring-account-ownership` |
| Profile edits | Only the person themselves can change their name, avatar or email | `H/70/faq` ; `docs/api/sections/users.md#L70-L127` |
| Public boards | "Public link" toggle: read-only, no login, nothing else in Fizzy visible. Includes public card pages and an optional public description. Unpublishing retires the link for good | `app/views/boards/edit/_publication.html.erb#L4` ; `config/routes.rb#L231-L256` ; https://fizzy.do/ai/tools |
| No external guests | No guest or client roles beyond public boards. Not stated anywhere; inferred from the role enum | `app/models/user/role.rb#L5` |

## 8. Sign-in and sessions

- **Passwordless email codes.** Fizzy emails a 6-character code that expires after
  15 minutes. There are no passwords. Sources: `H/70/faq` ; `app/models/magic_link.rb#L2-L3`.
- **Passkeys (WebAuthn)**, managed under My Profile, with known authenticators shown by
  name and icon. Sources: `H/63/my-profile` ; `app/models/passkey/authenticator.rb` ;
  `config/routes.rb#L214`.
- **Auto-login link or QR code** for another device. It's a single-use link, regenerable,
  and expires after 4 hours. Sources: `H/63/my-profile` ("your login link") ;
  `app/views/users/_transfer.html.erb#L6-L18` ; `app/models/identity/transfer.rb#L2`.
- **Email change** is confirmed through the new address. The token expires in 30 minutes,
  and requests are limited to 5 per hour. Source: `docs/api/sections/users.md#L101-L140`.
- **Connected apps.** Lists OAuth-connected apps and revokes them, with an option to
  remove webhooks an app created. Sources: https://fizzy.do/ai ;
  `app/models/webhook.rb#L32-L40`.
- **Time zone** per user, set from a browser cookie or the API. Sources:
  `app/javascript/controllers/timezone_cookie_controller.js` ;
  `docs/api/sections/identity.md#L48`.

## 9. Integrations

### REST API

- **Coverage.** JSON API over identity, account, boards, columns, cards, pins, steps,
  comments, reactions, tags, users, activities, notifications, rich text and uploads,
  exports and webhooks. Source: `docs/api/README.md#L6-L24`.
- **Conventions**:
  - ETag/`If-None-Match` caching.
  - `Link: rel="next"` pagination.
  - Array params such as `tag_ids[]`.
  - Multipart uploads.
  - Sanitized HTML for rich text.
  - Bearer challenges per RFC 6750.

  Source: `docs/api/README.md#L35-L160`.
- **Undocumented JSON endpoints** [code-only in API docs, used by MCP]:
  - Lane lists: `GET /boards/:id/columns/stream|not_now|closed.json`.
  - `PATCH /boards/:id/involvement.json`.
  - `POST /cards/:n/publish.json`.
  - `POST /cards/:n/self_assignment.json`.
  - `POST /cards/:n/reading.json`.
  - `GET /notifications/tray.json`.
  - `GET /search.json`.
  - `POST /columns/:id/left_position.json`.

  Sources: https://fizzy.do/ai/tools ; `config/routes.rb`.

### Authentication for integrations

- **Personal access tokens** (My Profile → Developer), scoped `Read` or `Read + Write`.
  They can also be minted through the API. Sources:
  `docs/api/sections/authentication.md#L8-L16`, `#L132` ; `H/67/webhooks`.
- **Magic-link API flow** for native apps (`pending_authentication_token`, then
  `session_token`). Source: `docs/api/sections/authentication.md#L41-L130`.
- **OAuth 2.1 authorization server**:
  - Authorization code with PKCE (S256 only).
  - Discovery (RFC 8414, RFC 9728).
  - Dynamic client registration (loopback, `https`, `cursor://`, `claude://`).
  - Refresh rotation with 1-hour access tokens.
  - 90-day idle grant expiry and revocation.
  - Token exchange for the hosted MCP server.
  - Client ID Metadata Documents.

  It is **off by default when self-hosted** (`OAUTH_ACCEPTANCE_ENABLED`). Sources:
  `docs/oauth/spec_conformance.md#L9-L23` ; `docs/docker-deployment.md#L163-L176` ;
  `config/routes.rb#L4-L19`.
- **OAuth apps can't touch some data.** They can't read or reset join codes or create
  account exports, and they only see webhook secrets once. Sources:
  `docs/api/sections/account.md#L39` ; `docs/api/sections/exports.md` ;
  `docs/api/sections/webhooks.md`.

### Webhooks

| Feature | Description | Source |
|---|---|---|
| Scope | Per board, account admins only. Created from the "world" icon on a board | `H/67/webhooks` ; `docs/api/sections/webhooks.md#L3` |
| Events | `card_assigned`, `card_closed`, `card_postponed`, `card_auto_postponed`, `card_board_changed`, `card_published`, `card_reopened`, `card_sent_back_to_triage`, `card_triaged`, `card_unassigned`, `comment_created` | `app/models/webhook.rb#L10-L22` ; `docs/api/sections/webhooks.md#L68` |
| Native formats | URLs for Slack, Campfire and Basecamp chat are detected and sent a formatted message (Slack payload, HTML, or form-encoded). Everything else gets JSON | `app/models/webhook.rb#L4-L6` ; `app/models/webhook/delivery.rb#L141-L160` |
| Signing | `X-Webhook-Signature` (HMAC-SHA256 of the body with a per-webhook secret) plus `X-Webhook-Timestamp` | `app/models/webhook/delivery.rb#L130-L139` |
| Delivery | 7-second timeout, response capped at 100 KB, ports 80 and 443 only, SSRF guard (`surfguard`) | `app/models/webhook/delivery.rb#L8-L10` ; `app/models/webhook.rb#L8-L9` ; `Gemfile` |
| Auto-deactivation | After 10 consecutive failures spanning at least 1 hour. You can reactivate it with `POST .../activation` | `app/models/webhook/delinquency_tracker.rb#L2-L3` ; `docs/api/sections/webhooks.md#L109` |
| Delivery log | Admins can list deliveries with request and response. Kept 7 days | `docs/api/sections/webhooks.md#L121` ; `app/models/webhook/delivery.rb#L7` |
| Immutable URL | The URL can't change after creation | `docs/api/sections/webhooks.md#L95` |

### Hosted MCP connector ("Use Fizzy with ChatGPT, Claude...")

- **Address and clients.** `https://mcp.fizzy.do/mcp` works with Claude (in the connector
  directory), ChatGPT/Codex, Cursor, Grok, VS Code and Claude Code. Source:
  https://fizzy.do/ai.
- **Tools.** 79 in total: 28 reads, 39 writes and 12 "sensitive" (the 9 permanent deletes
  plus publish, unpublish and access changes), as of `fizzy-mcp-server v0.2.6`. A
  read-only connection gets just the 28 reads. Sources: https://fizzy.do/ai ;
  https://fizzy.do/ai/tools.
- **Permissions and privacy.** The connector acts as you and sees only your boards. You
  choose one account when authorizing. Your data isn't used for training. It leaves out
  exports, join codes, roles, deactivation, email changes and webhooks. Source:
  https://fizzy.do/ai/tools.
- **Confirmation.** Sensitive tools ask you to confirm, using MCP input requests. Source:
  https://fizzy.do/ai/tools.

### CLI, SDKs, agent tooling (separate 37signals repos)

- **`fizzy` CLI** (Go). Installs through a script, Homebrew, AUR, Scoop, deb/rpm or
  `go install`. Features:
  - JSON envelope with "breadcrumbs" and built-in `--jq`.
  - `fizzy doctor`.
  - Profiles and a per-repo `.fizzy.yaml`.
  - Attachments.
  - `fizzy setup claude` (Claude plugin and skill).
  - `fizzy mcp`, a local stdio MCP server, read-only unless `--writes`.

  Source: https://github.com/basecamp/fizzy-cli (README).
- **Fizzy SDK** (MIT) for Go, TypeScript, Ruby, Swift, Kotlin and Rust. It handles
  bearer, cookie and magic-link auth, retry, pagination, ETag caching, webhook
  verification and a circuit breaker. Source: https://github.com/basecamp/fizzy-sdk.
- **Agent skills and plugins** for Claude, Cursor and others. Sources:
  https://github.com/basecamp/skills ; https://github.com/basecamp/plugins.
- **fizzy-popper** (experimental). An implementation of OpenAI's Symphony spec: a card
  tagged `#agent-instructions` turns its column into an agent queue, with backend and
  completion tags. Source: https://github.com/basecamp/fizzy-popper.

### Not offered

- **No two-way integrations**, and no imports from Trello, Jira, GitHub Issues, Basecamp
  and so on. Sources: `H/70/faq` ; https://fizzy.do (FAQ).

## 10. Import, export and account lifecycle

| Feature | Description | Source |
|---|---|---|
| Account export | Admins and owners: "Begin export..." runs in the background and emails a ZIP. The link expires after 24 hours. The ZIP is a full data-transfer manifest: users, boards, columns, cards, comments, steps, events, notifications, webhooks, attachments, and so on | `H/85/exporting-importing` ; `docs/api/sections/exports.md#L11-L31` ; `app/models/account/data_transfer/manifest.rb` |
| Account import | At signup, upload an export ZIP to recreate the account. Works across instances, SaaS to self-hosted or back. Server-side `script/import-account` handles huge ZIPs, and the import checks for free disk space first | `H/85/exporting-importing` ; `docs/docker-deployment.md#L177-L186` ; `app/models/account/import.rb#L92-L99` |
| Personal data export | Any user: a ZIP of `<number>.json` for every card they can access (title, board, status, description HTML, comments) plus attachments | `H/63/my-profile` ; `app/models/user/data_export.rb` ; `app/models/card/exportable.rb` |
| Cancel account | "Delete account..." takes effect at once. Data is deleted after 30 days (an incineration job runs every 8 hours). Support can restore an account inside that window. Inactive accounts may be auto-cancelled with notice | `H/84/canceling-your-account` ; `app/models/account/incineratable.rb#L4` ; `config/recurring.yml#L54-L56` |

## 11. Mobile, PWA and offline

- **Native iOS app** "Fizzy - Kanban" by 37signals LLC. Version 1.0 released 2026-04-09,
  free, iOS 18+. Sources: https://apps.apple.com/us/app/fizzy-kanban/id6757760561
  (iTunes lookup API).
- **Native Android app** "Fizzy - Kanban" (`do.fizzy.app`), by 37signals, last updated
  13 Nov 2026. Source: https://play.google.com/store/apps/details?id=do.fizzy.app.
- **Hotwire Native shells** [code-only]. Path configurations are served at
  `/client_configurations/{ios,android}_v1`, with modal routes and pull-to-refresh, plus
  bridge components (stamp, overflow menu, share, text size, buttons). Sources:
  `app/views/client_configurations/android_v1.json` ;
  `app/javascript/controllers/bridge/`.
- **PWA install** in Chrome, Edge and Safari ("Add to Dock"). The manifest has
  shortcuts such as Notifications. Sources: `H/78/apps` ;
  `app/views/pwa/manifest.json.erb#L22-L30`.
- **Offline support** [code-only]. The service worker (Turbo's `offline-cache` branch)
  caches pages, assets and attachments up to 2 MB each, so boards and cards can be read
  offline. Signing out clears the cache. Sources:
  `app/views/pwa/service_worker.js.erb#L1-L60` ; `Gemfile` (turbo-rails `offline-cache`)
  ; `app/views/my/menus/_settings.html.erb`.

## 12. Keyboard shortcuts

From `H/69/keyboard-shortcuts`:

| Scope | Action | Key |
|---|---|---|
| Global | Home / Assigned to me / Added by me | `1` / `2` / `3` |
| Global | Search | `K` |
| Global | Pin tray | `P` |
| Global | Notification settings | `N` |
| Global | Fizzy menu | `J` (also `Cmd+J` / `Ctrl+J`) |
| Global | Add a board | `B` |
| Global | Focus filter | `F` |
| Global | Go back | `←` |
| Global | Close dialog / cancel | `Esc` |
| Board | Move between columns / cards | `←` `→` / `↑` `↓` |
| Board | Open card | `Enter` |
| Board | Add card | `C` |
| Board | Not Now / Mark done | `[` / `]` |
| Board | Assign to me | `M` |
| Card | Edit | `E` |
| Card | Choose assignees | `A` |
| Card | Assign to me | `M` |
| Card | Mark done | `D` |
| Card | Tag | `T` |
| Card | Pin/unpin | `Shift+P` |
| Card | Watch/unwatch | `Shift+N` |
| Card | Golden ticket | `Shift+G` |
| Editor | Save / save and create another | `Cmd/Ctrl+Enter` / `Cmd/Ctrl+Shift+Enter` |

## 13. Theming and customization

- **Light, dark and auto theme**, set on My Profile ("Appearance") and stored per
  browser. Sources: `H/70/faq` ; `app/javascript/controllers/theme_controller.js#L18-L23`
  ; `app/views/users/_theme.html.erb`.
- **Color comes from columns.** Each column has one of 9 colors, and its cards take it
  on. Source: `docs/api/sections/columns.md#L128`.
- **Card header or background images.** Source: `H/53/adding-a-background`.
- **Avatars** are uploaded per user. Source: `docs/api/sections/users.md#L70-L93`.
- **No custom fields, card types, priorities, due dates or templates.** Nothing on the
  site or in the models offers these: no due-date or priority attribute on `Card`, and
  templates are denied in `H/70/faq`. Sources: `app/models/card.rb` ; `H/70/faq`.
- **Easter eggs** [code-only]:
  - Typing "pivotal" in the Fizzy menu reveals a "Trackah!" item with a sound.
  - Holding `Shift` while dragging a card across columns plays notes.
    `Shift+1…9` picks the instrument: vibes, banjo, harpsichord, mandolin and more.

  Sources: `app/views/my/menus/_extras.html.erb#L1-L3` ;
  `app/javascript/controllers/drag_and_strum_controller.js#L61-L80`.

## 14. AI

- **No built-in AI.** "We didn't add artificial intelligence, we just removed all the
  stupid from typical kanban implementations." Sources: https://fizzy.do (FAQ) ;
  `H/70/faq`.
- **AI was tried and dropped.** DHH says that over 18 months "Fizzy had all sorts of
  attempts" at AI features, "So we didn't ship." Source: https://world.hey.com/dhh
  (excerpt of "Basecamp becomes agent accessible", 2026-03-25).
- **Bring your own assistant** through the hosted MCP server, the CLI's MCP mode, or
  agent skills (see §9). Source: https://fizzy.do/ai.
- **LLM-ready text export** [code-only]. `Card#to_prompt` and `Event#to_prompt` produce
  plain-text "BEGIN OF CARD …" blocks, but the app has no LLM client and nothing calls
  them; they look like leftovers from the abandoned AI work. Sources:
  `app/models/card/promptable.rb#L8-L30` ; `app/models/event/promptable.rb`.

## 15. Self-hosting

| Item | Detail | Source |
|---|---|---|
| License | **O'Saasy**: MIT terms plus "No licensee ... may ... offer it to third parties as a hosted, managed, or SaaS product ... where the primary value of the service is the functionality of the Software itself." DHH: "not technically Open Source™, but the source sure is open" | `LICENSE.md` ; https://fizzy.do/license ; https://world.hey.com/dhh/fizzy-is-our-fun-modern-take-on-kanban-and-we-made-it-open-source-54ac41b6 |
| Same code as the SaaS | 37signals runs the open-source code plus a vendored `saas/` engine (billing, native push, metrics, hotcell attachment sandbox) | https://world.hey.com/dhh/fizzy-is-our-fun-modern-take-on-kanban-and-we-made-it-open-source-54ac41b6 ; `docs/development.md#L77` ; `saas/README.md` |
| ONCE installer | `curl https://get.once.com/fizzy \| sh`. Handles setup and automatic updates on one machine (the ONCE app server gives zero-downtime upgrades and backups) | `README.md#L10-L14` ; https://world.hey.com/dhh/once-again-3e99f755 |
| Docker | `ghcr.io/basecamp/fizzy:main`. Persistent volume at `/rails/storage`. Thruster serves port 80 and 443, with automatic TLS when `TLS_DOMAIN` is set (or `DISABLE_SSL`). Includes a docker-compose example | `docs/docker-deployment.md#L7-L77`, `#L188-L215` ; `Dockerfile#L87-L91` |
| Kamal | Fork the repo, edit `config/deploy.yml` and `.kamal/secrets`, run `kamal setup` | `docs/kamal-deployment.md#L12-L15` |
| Database | **SQLite by default, MySQL supported** (`DATABASE_ADAPTER=mysql`). CI tests both. The hosted SaaS runs MySQL (after a pre-launch per-tenant-SQLite experiment was abandoned) | `docs/development.md#L54` ; https://dev.37signals.com/fizzy-infrastructure/ |
| Background jobs, cache, cable | Solid Queue, Solid Cache and Solid Cable: no Redis. Mission Control Jobs UI at `/admin/jobs` (staff) | `Gemfile` ; `config/routes.rb#L299-L301` |
| File storage | Local disk, or S3-compatible (`ACTIVE_STORAGE_SERVICE=s3`, endpoint, path style, checksum options) | `docs/docker-deployment.md#L131-L152` |
| Email | SMTP settings (`SMTP_*`, `MAILER_FROM_ADDRESS`). Without SMTP, sign-in codes appear in the container logs | `docs/docker-deployment.md#L78-L98` |
| Required config | `SECRET_KEY_BASE`, `BASE_URL`, VAPID keys for push. Optional `OAUTH_TOKEN_PEPPER`, so tokens survive a key change | `docs/docker-deployment.md#L35-L118` |
| Tenancy | Single account by default: signups close after the first account. `MULTI_TENANT=true` allows many | `docs/docker-deployment.md#L154-L159` ; `app/models/account/multi_tenantable.rb#L5-L10` |
| OAuth and MCP clients | Off by default (`OAUTH_ACCEPTANCE_ENABLED=true` to enable), with an emergency issuance switch | `docs/docker-deployment.md#L161-L176` |
| Migration | Account export and import between instances (§10) | `docs/docker-deployment.md#L177-L186` |
| Health | `GET /up` | `config/routes.rb#L286` |
| Recurring jobs | Notification bundles, auto close, tag cleanup, export/import/webhook/OAuth cleanups, incineration | `config/recurring.yml` |
| Storage cap | None in open-source mode. The 1 GB cap lives in the `saas/` engine | `saas/app/models/account/storage_limited.rb` |
| Community | PRs and GitHub Discussions | `H/75/open-source` ; https://github.com/basecamp/fizzy/discussions |

## 16. Other

- **Help guide.** 40 pages at help.fizzy.do, plus video walkthroughs (17-minute tour,
  feature clips). Support is at `support@fizzy.do`. Sources: `H/81/video-walkthroughs` ;
  `H/71/contact-us`.
- **Status page.** https://www.37status.com. Source: https://fizzy.do (footer).
- **Security hardening** [code-only]:
  - CSP with a Trusted Types report-only pilot.
  - Tokens stored as HMAC digests.
  - Webhook and push SSRF policy.
  - Attachment processing sandboxed in a "hotcell" container (SaaS).

  Sources: `config/routes.rb#L290-L293` ; `docs/docker-deployment.md#L50-L54` ;
  `saas/README.md`.
- **English UI only.** The only locale is `config/locales/en.yml` [code-only].

---

## Sources

**Product site and help**

- https://fizzy.do (home and FAQ, fetched 2026-11-30)
- https://fizzy.do/ai and https://fizzy.do/ai/tools (hosted MCP connector)
- https://fizzy.do/license
- https://help.fizzy.do/3/fizzy-help-guide (all 40 pages, ids 39–85)

**Repository** (https://github.com/basecamp/fizzy at `d2e0be327a2b45fdc524ef88e50355b0bafb5374`)

- `README.md`, `LICENSE.md`, `config/routes.rb`, `config/recurring.yml`,
  `config/search.rb`, `Gemfile`, `Dockerfile`
- `docs/api/README.md` and `docs/api/sections/*.md`
- `docs/docker-deployment.md`, `docs/kamal-deployment.md`, `docs/development.md`,
  `docs/oauth/spec_conformance.md`
- `app/models/**`, `app/controllers/**`, `app/views/**`, `app/helpers/**`,
  `app/javascript/**`, `saas/**` (paths cited inline)
- Commits `964915bc665b4a8be86303200a5f643d1b41cdb2` and
  `a761d809aef1763fa9e595f5cdd23fa7d6f1aae9` (removal of paid plans, 2026-03-17)

**Sibling repos**

- https://github.com/basecamp/fizzy-saas (archived 2025-12-16; launch `Plan`
  model at `01e8310`)
- https://github.com/basecamp/fizzy-cli
- https://github.com/basecamp/fizzy-sdk
- https://github.com/basecamp/fizzy-popper
- https://github.com/basecamp/skills
- https://github.com/basecamp/plugins

**37signals and founders**

- https://world.hey.com/jason/introducing-fizzy-our-newest-product-83a4144f (launch, pricing)
- https://world.hey.com/dhh/fizzy-is-our-fun-modern-take-on-kanban-and-we-made-it-open-source-54ac41b6
- https://world.hey.com/dhh/once-again-3e99f755 (ONCE app server, 2026-03-16)
- https://world.hey.com/dhh (index excerpt of "Basecamp becomes agent accessible", 2026-03-25)
- https://x.com/jasonfried/status/1995886683028685291 (launch, 2025-12-02) and
  https://x.com/jasonfried/status/2036177960005410957 (free, 2026-03-23), read via X oEmbed
- https://dev.37signals.com/fizzy-infrastructure/ (2026-02-26)
- https://dev.37signals.com/lexxy-1-0/ (2026-09-28)

**Stores and archives**

- https://apps.apple.com/us/app/fizzy-kanban/id6757760561 (via `itunes.apple.com/lookup`)
- https://play.google.com/store/apps/details?id=do.fizzy.app
- Wayback captures of fizzy.do: 20251202170723 (launch pricing), 20260310141002 (still
  $20), 20260316200335 (free copy)

**Leads only**

Third-party sources used only to find primary ones: AlternativeTo's March 2026 news post
pointed to Jason's "completely free" tweet.

## Unverified / open questions

- **Per-file upload size limit.** None found in app code or config; one third-party
  listing claims 10 MB. Unverified.
- **Price of the launch-era 50 GB storage add-on.** Never stated on any page read, and
  the launch `Plan` model has no add-on.
- **Date the hosted service went free.** The site copy changed by 2026-03-16 20:03 UTC
  (Wayback), the commits are dated 2026-03-17, and Jason's tweet is 2026-03-23. The
  exact switch-over moment is unclear.
- **Android release date.** Not confirmed from the Play listing; only "updated
  13 Nov 2026" was readable. iOS 1.0 is 2026-04-09.
- **Self-hosted instances and the native apps.** The code serves native path configs to
  any instance, but APNs/FCM push lives only in the SaaS engine. Whether the
  iOS/Android apps can point at a custom server is unverified.
- **PDF and video previews when self-hosted.** The SaaS does this in the hotcell
  sandbox. The open-source Dockerfile installs `libvips` but no `ffmpeg` or `poppler`,
  so attachment previews beyond images probably don't render in the stock image.
  Untested.
- **`fizzy-mcp-server` source.** It isn't public (`basecamp/fizzy-mcp-server` doesn't
  resolve). Tool counts and v0.2.6 come from fizzy.do/ai/tools only.
- **Inconsistent stalled threshold in code.** The "Stalled" filter uses a fixed 14 days
  (`app/models/card/stallable.rb#L4`). The card bubble uses 25% of the auto-close period
  (`app/helpers/entropy_helper.rb#L13`). Which one the product intends is unclear.
- **Outdated help FAQ.** It still says Fizzy has "no two-way integration" and no AI.
  That predates the write-capable MCP connector; the connector isn't built-in AI, but
  the help guide doesn't mention it at all.
- **Unclear routes.** `cards/previews` (`config/routes.rb#L98-L100`) and
  `boards.workflow_id` (`app/models/filter.rb#L53`) look like hover previews and a
  leftover "workflow" concept. Their purpose wasn't confirmed.
- **Launch details not read.** The 37signals podcast episodes ("Picking pricing",
  "Launch day", "Fizzy Q's and A's") and the Basecamp newsletter of 2025-12-11 were found
  but not read.
