# Copy standard

How kurra talks: every word a person reads in the console, in a toast, a dialog, an error, a tooltip or a screen
reader announcement. It is written for the engineers and designers who write that copy and for the translators who
will carry it into other languages. The mechanical rules are enforced by lint where they can be; the rest is
judgment, and this page is how we make that judgment the same everywhere.

Short version: **say what is true, say what it means for the reader, say what they can do next, and stop.**

## Contents

1. [Voice and tone](#voice-and-tone)
2. [Grammar and mechanics](#grammar-and-mechanics)
3. [How we talk about kurra](#how-we-talk-about-kurra)
4. [Patterns by element](#patterns-by-element)
5. [Explaining technical things](#explaining-technical-things)
6. [Writing for translation](#writing-for-translation)
7. [Inclusive and accessible language](#inclusive-and-accessible-language)
8. [Style references](#style-references)
9. [Before you ship: checklist](#before-you-ship-checklist)
10. [Existing copy that does not follow this yet](#existing-copy-that-does-not-follow-this-yet)

## Voice and tone

kurra sits between a team's build systems and the public package registries, and it decides what is allowed in. The
people reading its copy are engineers, platform owners and security reviewers, often mid-task and sometimes
mid-incident. They are competent, busy and a little suspicious of software that talks too much. Our voice earns trust
by being exact and calm.

| We are         | So we                                                                            | We are not           | So we never                                                    |
| -------------- | -------------------------------------------------------------------------------- | -------------------- | -------------------------------------------------------------- |
| **Clear**      | use the plain word, one idea per sentence, the real name of the thing            | clever               | use puns, metaphors or jargon we invented                      |
| **Precise**    | give the number, the name, the permission, the scope                             | vague                | write "something went wrong" when we know what did             |
| **Calm**       | state problems and risks flatly, in proportion to their weight                   | alarmist or cheerful | use exclamation marks, "Oops", "Uh oh", "Awesome", or all caps |
| **Direct**     | speak to the reader as "you", in the active voice                                | formal or corporate  | write "the user", "one", or "kindly"                           |
| **Respectful** | assume the reader is capable, and never blame them                               | condescending        | write "simply", "just", "easy", "obviously", or "as you know"  |
| **Honest**     | say what a change cannot undo, what a plan does not include, what we do not know | salesy               | hide a limit behind a button or dress an upsell as a warning   |

### Tone shifts with the moment

The voice stays the same; the temperature moves. Match the weight of the message to the weight of the event.

| Moment                   | Tone                                                 | Example                                                                                            |
| ------------------------ | ---------------------------------------------------- | -------------------------------------------------------------------------------------------------- |
| Routine success          | Brief, past tense, no celebration                    | `Policy saved`                                                                                     |
| Loading                  | A noun phrase, no ellipsis                           | `Loading roles`                                                                                    |
| Empty (first run)        | Welcoming, points to the next step                   | `No mirrors yet` / `A mirror caches packages from an upstream registry. Add one to get started.`   |
| Empty (nothing matches)  | Neutral, offers a way out                            | `No mirrors match these filters`                                                                   |
| Error                    | Plain, specific, helpful, never blaming              | `Couldn't load roles` / `The server didn't respond. Try again.`                                    |
| Permission or plan limit | Matter of fact, names the exact gap                  | `You can't view roles` / `Viewing roles needs the roles:read permission on this tenant.`           |
| Destructive              | Serious, concrete about consequences                 | `Purge npm-public content?` / `This permanently deletes 1,204 cached versions. You can't undo it.` |
| Security finding         | Factual and proportionate: what, how bad, what to do | `3 versions are Quarantined by the high severity threshold.`                                       |

## Grammar and mechanics

**Case.** Sentence case everywhere: page titles, section headings, buttons, tabs, column headers, menu items,
dialog titles. Capitalize only the first word and proper nouns. Product terms follow the glossary below, not a habit of
capitalizing important words. Field labels are a noun in sentence case, at most 40 characters, with no trailing colon
(`kurra/field-label`).

**Person and voice.** Address the reader as "you" and "your". Use the active voice and the present tense. Say who does
what: "kurra checks the advisory feed every hour", not "the advisory feed is checked".

**Contractions.** Use them. They keep the voice human: `can't`, `couldn't`, `isn't`, `doesn't`, `you'll`. Use one form
consistently: write "Couldn't load roles", never "Could not load roles" or "Cannot load roles". That includes
destructive confirmations: "You can't undo this" is as clear as the long form, and sounds like a person.

**Punctuation.**

- A full sentence ends with a period. A label, title, button, column header, chip or tooltip fragment does not.
- No em dashes, anywhere (`kurra/no-em-dash`). Use a comma, a colon, parentheses or two sentences.
- No exclamation marks. No ellipsis, in loading text or anywhere else. Use "Loading roles", not "Loading roles...".
- Use the Oxford comma: "npm, PyPI, and Maven".
- Use "and", never "&". Use curly quotation marks and apostrophes in prose, and straight ones inside code font.
- A colon introduces a list or an explanation. Do not put one at the end of a label.
- Parentheses are for an aside the reader can skip. If it matters, it is not an aside.

**Words and numbers.**

- American English: `organization`, `license`, `color`, `behavior`.
- Numerals for every number, always: "3 days", "1 version", "10 minutes". Format with the locale helpers
  (`useFormat`, `formatNumber`), never by hand, so separators follow the language.
- Spell out no Latin abbreviations: write "for example", "that is", "and so on", not "e.g.", "i.e.", "etc.".
- Spell out abbreviations on first use in a screen unless the audience knows them cold (CI, URL, API, SBOM, CVE, CIDR are
  fine; "SoD" is not).
- Put identifiers, permissions, paths, commands, headers and values in code font, with backticks in a message
  (`roles:write`, `Authorization`, `10.0.0.0/8`). Do not put product nouns in code font.
- Dates and times: relative for recent events ("3 hours ago"), with the exact instant in UTC on hover or in a table
  cell. Times that matter to an audit are shown in UTC and labeled.
- Keyboard keys are written as the key: `Esc`, `Enter`, `Cmd+K`. Use the `Kbd` component, not raw text.

**Length.** Prefer one short sentence. Aim for 25 words or fewer; never more than two sentences in an inline message.
If it needs more, it is documentation: link to it.

**Banned words and phrases.** `please` (unless we are asking for a real favor, which we never are), `simply`, `just`,
`easy`, `easily`, `obviously`, `successfully`, `oops`, `uh oh`, `awesome`, `whoops`, `invalid` as a whole message,
`illegal`, `abort`, `kill`, `blacklist`, `whitelist`, `master`, `slave`, `sanity check`, `dummy`, `click here`, `submit`
as a button, and `OK` or `Yes` as a button.

## How we talk about kurra

**kurra** is written in lowercase, always. If a sentence would start with it, rewrite the sentence. kurra is a caching
gateway for package registries with security and compliance built in: it pulls packages from the registries a team
already uses, keeps a copy, and decides what may be installed. Describe it by what it does for the reader ("kurra
stores a copy"), not by what it is ("our proprietary gateway platform").

### The structure

The console is organized in four sections. Use these names, exactly, wherever the section is referred to.

| Section          | What lives there                                                    |
| ---------------- | ------------------------------------------------------------------- |
| **Registry**     | Mirrors and hosted registries: where packages come from and go      |
| **Access**       | Roles, permissions, tokens: who can do what                         |
| **Compliance**   | Governance, policies and security advisories: what may be installed |
| **Organization** | Activity, tenants and settings for the whole organization           |

**Search** is the package browser and sits beside them. **Account** is the person, not the organization.

### Glossary

One concept, one word. If a word is in the left column, it is the only word the interface uses for it.

| Term                | Means                                                                                                                   | Use                                                   | Do not use                                                                                     |
| ------------------- | ----------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------- | ---------------------------------------------------------------------------------------------- |
| **organization**    | The top-level account: billing, members, plan, shared policy                                                            | `Organization` as a section; "your organization"      | company, account, workspace, team                                                              |
| **tenant**          | An isolated space inside an organization with its own registries, bucket, tokens and policy                             | "this tenant", "the tenant's bucket"                  | project, environment, workspace, namespace                                                     |
| **mirror**          | A registry in kurra that pulls from an upstream and caches what clients ask for                                         | "Add mirror", "this mirror"                           | proxy, remote, pull-through cache (in UI copy)                                                 |
| **hosted registry** | A registry in kurra that your teams publish to; kurra stores the packages                                               | "Create hosted registry"; **Hosted** as a tab         | private registry, internal repo, local registry                                                |
| **upstream**        | The external registry a mirror pulls from (for example registry.npmjs.org)                                              | "Pulls from this upstream"                            | origin, source registry, remote                                                                |
| **ecosystem**       | A package manager and its format: npm, PyPI, Maven, NuGet, Cargo, Go, OCI, and so on                                    | "Ecosystem"                                           | language, type, platform, registry type                                                        |
| **package**         | A named thing you install; it has versions                                                                              | "package", "version"                                  | artifact (except in the hosted-artifact sense), library, module (unless the ecosystem says so) |
| **verdict**         | kurra's decision about a package version: **Allowed**, **Quarantined**, **Blocked** (and **Scanning** while it decides) | the four labels, capitalized when they name the state | approved, rejected, denied, flagged, held, pending                                             |
| **policy**          | The rules that produce verdicts: which ecosystems and which advisory severities                                         | "enforcement policy", "this policy"                   | ruleset, guardrail, profile                                                                    |
| **advisory**        | A published security notice about a package version (CVE, GHSA)                                                         | "security advisory", "advisory"                       | vulnerability report, alert (alert is for UI alerts)                                           |
| **role**            | A named bundle of permissions                                                                                           | "Admin role", "custom role"                           | group, profile, level                                                                          |
| **permission**      | One thing a role may do, written `resource:action`                                                                      | "needs the `roles:read` permission"                   | privilege, right, scope (scope is for tokens)                                                  |
| **plan**            | What the organization has bought                                                                                        | "isn't included in your plan", "Requires Enterprise"  | license, entitlement, tier, package (in this sense), edition                                   |
| **token**           | A credential a person or machine uses to call kurra                                                                     | "personal token", "Create token"                      | key, API key, secret (unless it truly is one)                                                  |
| **credential**      | What kurra uses to authenticate to an upstream                                                                          | "upstream credential"                                 | login, password, auth                                                                          |
| **bucket**          | The object storage where a tenant's cached and hosted packages live                                                     | "the tenant's bucket"                                 | storage, store, S3 (unless it is specifically S3)                                              |
| **session**         | A signed-in browser                                                                                                     | "Browser sessions"                                    | login, connection                                                                              |
| **slug**            | The short URL-safe name of a registry                                                                                   | "slug"                                                | handle, id, key, shortname                                                                     |

Ecosystem and vendor names keep their own capitalization, even at the start of a label: **npm** (lowercase, so
rewrite a sentence that would begin with it), **PyPI**, **Maven**, **NuGet**, **Cargo**, **Go**, **OCI**, **Docker**,
**Helm**, **Composer**, **RPM**, **RubyGems**, **Terraform**, **GitHub**. Never translate or localize them.

### The destructive verbs

These four are not interchangeable, and the difference is what the reader needs to know before clicking.

| Verb        | Means                                                                     | Reversible       | Example          |
| ----------- | ------------------------------------------------------------------------- | ---------------- | ---------------- |
| **Remove**  | Hide it and stop serving it; kurra keeps it for a retention period        | Yes, **Restore** | `Remove mirror`  |
| **Restore** | Bring a removed thing back exactly as it was                              | n/a              | `Restore mirror` |
| **Purge**   | Permanently delete the stored content; the name or slug may stay reserved | **No**           | `Purge content`  |
| **Delete**  | Permanently delete a thing that has no removed state                      | **No**           | `Delete role`    |
| **Revoke**  | Permanently stop a token or session from working                          | **No**           | `Revoke token`   |

Use "Disable" only for something that can be switched back on, and "Block" only for the verdict.

## Patterns by element

Each pattern below is a template. The examples are real kurra strings or close to them.

### Page title and description

Title: the plural noun for a list, or the thing, in sentence case. `Mirrors`, `Roles`, `Security advisories`. The
document title is `Page | kurra`.

Description: one or two sentences saying what the page is for and what the reader can do there. Lead with the benefit,
then the mechanism.

> Registries my-tenant publishes to directly. Your CI and teams push packages to kurra, which stores them in the
> tenant's bucket and serves them back to clients.

Do not restate the title ("This page shows your mirrors"), and do not describe the layout.

### Buttons and links

- **Verb plus object**, naming the outcome: `Create token`, `Add mirror`, `Save policy`, `Sign out other sessions`.
- The primary action in a dialog repeats the verb and object of the title. A button never says `Submit`, `OK`, `Yes`,
  `Confirm` or `Continue` on its own.
- `Cancel` is `Cancel`. A dismissal that loses work says what it discards: `Discard changes`.
- A link says where it goes, in words the reader would search for: `View in Activity`, `Back to mirrors`. Never
  "click here" or "learn more" alone.
- Buttons that need a permission or plan the reader lacks are disabled with a reason, not hidden (see locked states).

### Form fields

- **Label:** a noun in sentence case, no colon: `Display name`, `Upstream URL`, `Retention`.
- **Helper text:** what the field does or the format it needs, as a sentence. It is always visible; it does not
  disappear when the reader types.
- **Placeholder:** an example value, never an instruction and never the only label: `https://registry.npmjs.org`.
  Placeholders hold realistic examples, not "Enter a name" or "Type here".
- **Validation:** say what is wrong and how to fix it, next to the field. `Enter a name. Try my laptop.` /
  `Use lowercase letters, numbers and hyphens.` Do not use "invalid", and never blame: not "You entered a bad URL".
- **Required and optional:** mark optional fields as `Optional` and leave required ones unmarked.

### Errors

Three parts, in this order, using only the ones that help: **what happened**, **why** (only if known and useful), **what
to do**.

| Weak                                     | Strong                                                                                   |
| ---------------------------------------- | ---------------------------------------------------------------------------------------- |
| `Error`                                  | `Couldn't load roles`                                                                    |
| `Something went wrong. Try again later.` | `Couldn't save the policy. Your changes are still here. Try again.`                      |
| `Invalid request (400)`                  | `Couldn't add the range: 10.0.0.0/33 isn't a valid CIDR block.`                          |
| `Could not connect`                      | `Couldn't reach registry.npmjs.org. Check the upstream URL and that kurra can reach it.` |

- The headline is a short fragment or sentence with no period (it is a title); the body is full sentences.
- Put the specific reason from the server after our sentence, never in place of it. Never show a raw status code or
  stack as the message; a copyable request ID may sit below it.
- Always say whether the reader's work is safe: "Your changes are still here" is worth the five words.
- A retry action is `Try again`.

### Empty states

There are three different empties. Each has its own job.

| Kind                   | Title says                                 | Description says                       | Action                 |
| ---------------------- | ------------------------------------------ | -------------------------------------- | ---------------------- |
| **First run**          | `No mirrors yet`                           | What the thing is for, in one sentence | The creating action    |
| **Nothing matches**    | `No mirrors match these filters`           | How to widen the search                | `Clear filters`        |
| **Cleared on purpose** | `Every Quarantined version has a decision` | What happens next                      | None, or a link onward |

### Locked states: permission and plan

These are the places we most easily sound unhelpful or pushy. Name the exact gap, say who can close it, and keep the
reader's current access clear.

- **Permission:** `You can't view roles` / `Viewing roles needs the `roles:read` permission on this tenant.` / action
  `Request access`, reason `Ask an organization owner for the Admin role.` Name the permission in code font and the role
  or person who can grant it.
- **Plan:** `Custom roles aren't included in your plan` / `Browse the permission bundle of every role. Enterprise plans
also let you build your own.` Say what still works. A plan limit is information, not a warning, and never uses red,
  "upgrade now", or a countdown.
- A plan-locked control shows a chip: `Requires Enterprise`. The word is the plan's name.

### Loading

A noun phrase naming what is loading, without an ellipsis: `Loading roles`. For work that takes a while, say what
kurra is doing: `Scanning 3 versions`. A loading message is also an announcement for assistive technology, so it must make
sense without the spinner.

### Success and toasts

Past tense, object first, no "successfully": `Policy saved`, `Token revoked`, `Mirror removed`. If the action has an
effect elsewhere, add a clause: `Mirror removed. Clients get a 404 until you restore it.` Give an `Undo` when the action
is reversible.

### Confirmation dialogs

- **Title:** the question, with the verb and the named object: `Remove mirror npm-public?`
- **Body:** the consequence first, then reversibility, then scope. `Clients using it fail until you restore it. kurra
keeps its content for 30 days.`
- **Confirm button:** the verb and object again: `Remove mirror`. The cancel button is `Cancel`.
- For permanent actions, say so in plain words and require the name or a phrase to be typed: `Type npm-public to
confirm`.
- A confirmation that weakens security says which protections it lowers: `Weaken enforcement?`

### Tables, tooltips, chips and labels

- **Column headers:** a short noun, sentence case, no punctuation: `Status`, `Created`, `Retention`. Use the same noun
  as the field that edits it.
- **Tooltips:** a fragment that adds information the label cannot hold. If the information is essential, it does not
  belong in a tooltip. Tooltips are never the only place a fact appears (touch and keyboard readers miss them).
- **Chips and badges:** one or two words: `Strict mode`, `Inherited`, `Requires Enterprise`.
- **Verdict pills:** exactly `Allowed`, `Quarantined`, `Blocked`, `Scanning`. A reason follows after a colon:
  `Quarantined: high severity advisory`.

### Counts, plurals and numbers

- Say the count and the noun: `3 mirrors`, `1 version`. Zero is a state, not a number: show `No mirrors`.
- Plural forms are never built by hand. Use the ICU `plural` macro (see below) so every language gets its own rules.
- When a list is truncated, say so and say how many: `Showing the newest 500 of 12,400 events.`

### Screen reader text and announcements

Accessible names are written copy too. Make them complete and specific: `Remove mirror npm-public`, not `Remove`. The
visible label must be contained in the accessible name. Announcements state the result, not the action: `3 results`,
`Selection cleared`.

## Explaining technical things

Our reader knows their field and not our model. The job is to connect the two.

1. **Lead with what it means for them,** then how it works. "Quarantined versions can't be installed until someone
   reviews them" before "kurra marks a version Quarantined when an advisory matches the threshold."
2. **Define a kurra term at its first appearance on a screen,** in a clause, not a footnote. "A mirror caches packages
   from an upstream, the registry it pulls from."
3. **One idea per sentence.** If a sentence holds a condition, an exception and a consequence, it is three sentences.
4. **Be concrete.** Use a real example in code font: `10.0.0.0/8`, `registry.npmjs.org`, `roles:write`. An example
   teaches faster than a definition.
5. **Name the rule, not the machinery.** "Versions published in the last 3 days are Quarantined" beats a description of
   the scheduler that applies it.
6. **Say what will happen to what.** Every consequence names a subject and an object: "Clients that pull from this
   mirror get a 404", not "Access will be affected".
7. **Disclose progressively.** The screen carries the fact and the next step. The reasoning lives one link away in the
   docs. Do not paste a paragraph into a tooltip.
8. **Security copy stays proportionate.** State the risk, its scope and the action. "3 versions of lodash match a
   critical advisory" is more alarming, and more useful, than "Danger! Critical vulnerabilities detected!".

### Before and after

| Before                                                             | After                                                                            | Why                               |
| ------------------------------------------------------------------ | -------------------------------------------------------------------------------- | --------------------------------- |
| `Are you sure you want to proceed?`                                | `Remove mirror npm-public?`                                                      | Names the action and the object   |
| `Success! Your policy has been successfully updated.`              | `Policy saved`                                                                   | Plain, past tense, no celebration |
| `You do not have the necessary privileges to perform this action.` | `You can't remove mirrors. Ask a tenant admin for the Admin role.`               | Specific gap and a way forward    |
| `Error: invalid input`                                             | `Use lowercase letters, numbers and hyphens.`                                    | Says how to fix it                |
| `Click here to learn more about quarantine.`                       | `How quarantine works`                                                           | Link text says where it goes      |
| `Please note that this action cannot be undone.`                   | `This permanently deletes the content. You can't undo it.`                       | No filler; says what is lost      |
| `The system will attempt to retrieve the upstream package.`        | `kurra pulls the package from the upstream the first time a client asks for it.` | Active voice, real subject        |

## Writing for translation

Every string will be translated. Writing that is easy to translate is also easier to read, so these are not a tax.

1. **Write whole sentences as one message.** Never join fragments, and never split a sentence around a variable or a
   link. Word order differs by language; a message built from pieces cannot be reordered. Use named placeholders and
   rich-text tags: `<Trans>Delete <b>{name}</b></Trans>`, not `"Delete " + name`.
2. **Plurals and gender use ICU, not code.** `plural(count, { one: "# version", other: "# versions" })`. Never write
   `n === 1 ? ...`. Some languages have more than two plural forms.
3. **Do not hardcode numbers, dates or lists.** Use `useFormat` or `formatNumber`. Do not write a comma list by joining
   with `", "`; use the list formatter.
4. **Name placeholders for meaning:** `{name}`, `{count}`, `{days}`, not `{0}` or `{x}`. A translator sees the name.
5. **Add a translator comment when the word is ambiguous.** "Show" (verb or noun), "Mirror" (noun in kurra, never a verb),
   "Hosted" (a tab), "Strict mode" (a setting name). `t({ comment: "Column header: when the registry was created." })`.
6. **Avoid idiom, metaphor, humor and wordplay.** "Under the hood", "out of the box", "heads up" and "on the fly" do not
   translate and are not as clear in English either.
7. **Avoid directional and positional words.** "Above", "below", "left" and "right" break in right-to-left languages and on
   small screens. Say "Confirm to enable Done", not "Confirm above to enable Done".
8. **Be unambiguous with pronouns.** Repeat the noun when "it" or "this" could point at two things.
9. **Leave room.** Translated text is often 30 to 40 percent longer. Do not rely on a string being short to fit a
   layout; the layout carries truncation and wrapping, and the pseudo-locale (`en-XA`) is how we check.
10. **Keep names and technical tokens out of the message.** Pass package names, slugs, permissions and ecosystem
    names in as placeholders so they are never translated or reflowed.
11. **No text in images, no text built in CSS content.** Anything a person reads is a message.
12. **Do not rely on punctuation as meaning.** A trailing colon, a slash or an ellipsis can mean different things in
    other languages. Keep them out of the message when they are layout, not language.

The `kurra/no-jsx-literal` and `lingui/*` lint rules catch the structural mistakes. The review catches the rest.

## Inclusive and accessible language

- **Plain language.** Prefer the short, common word: "use", not "utilize"; "start", not "initiate"; "about", not
  "approximately"; "need", not "require" (except when naming a plan: `Requires Enterprise`).
- **Terms.** `allowlist` and `blocklist`, never `whitelist` and `blacklist`. `Primary` and `replica`, never `master` and
  `slave`. `Check`, not `sanity check`. `Placeholder` or `example`, not `dummy`.
- **People.** Use "they" for an unspecified person. Do not assume a role, a gender, or that the reader works alone.
- **Never depend on color, position or sound alone.** "The red row" and "the button on the right" exclude people. Name the
  thing.
- **Link text stands alone.** It is read out of context by screen readers. `View advisory GHSA-xxxx`, not `here`.
- **Headings describe their section,** in order, so a reader navigating by heading can follow the page.
- **Do not use symbols as words.** Do not write `+` for "and", `→` for "then", or `✓` for "done" in copy. Icons are
  decorative or have their own accessible name.

## Style references

We write a product interface, not documentation, so our strings are shorter than any of these. The qualities we borrow
are the ones the best infrastructure documentation shares.

- **GitHub Docs:** task-first, second person, sentence-case headings, one imperative sentence per step. We borrow the way
  every sentence tells the reader what to do or what is true, without throat-clearing.
- **AWS documentation:** precise, consistent service and resource names, and an exact account of permissions and
  limits. We borrow the discipline of one term per concept and of naming the exact permission or quota that applies.
- **Cilium documentation:** technically exact and concrete, written for a reader who is competent and short of time. We
  borrow the habit of showing the real command, value or path instead of describing it.
- **Akuity and Kargo documentation:** short definitions of a small vocabulary (what a Stage or Freight is) used the same
  way every time. We borrow the idea that a small, consistently used glossary is what makes a complex system learnable.

Where they differ from us: documentation can run long and explain; the console must say the least that is still
complete. Where they agree with each other (second person, active voice, no filler, concrete examples, consistent
terms), we agree with them.

## Before you ship: checklist

- [ ] Sentence case, and no em dash, exclamation mark or ellipsis.
- [ ] Contractions used (`can't`, `couldn't`), never `cannot` or `could not`, and no banned word.
- [ ] Glossary terms used exactly; nothing in the "do not use" column.
- [ ] Every error says what happened, and what to do if there is something to do.
- [ ] Every empty and locked state has a title, a reason and an action or a way forward.
- [ ] Destructive actions name the object, the consequence and whether it can be undone, and use the right verb (Remove,
      Purge, Delete, Revoke).
- [ ] Buttons are verb plus object. Links say where they go.
- [ ] The text is one message per sentence: no concatenation, no `n === 1`, named placeholders, a translator comment on
      anything ambiguous.
- [ ] Numbers, dates, lists and plurals go through the locale helpers.
- [ ] Accessible names are complete and contain the visible label. Nothing depends on color or position alone.
- [ ] Read it out loud. If you would not say it to a colleague at the next desk, rewrite it.

## Existing copy that does not follow this yet

Fix these when you touch the file, and do not copy them.

- **`Could not` and `cannot`** in some messages (`Could not load policy`, `You cannot view policy`) where the rest of the
  product says `Couldn't` and `can't`.
- **Sentences built from fragments**, such as `revokeTokenEffectBefore: "Anything still using "` followed by a value and
  another string. These cannot be translated; each becomes one message with a placeholder.
- **Positional and filler wording**, such as `Confirm above to enable Done`.
- **An ampersand** in `Governance & SBOM`: write `Governance and SBOM`.
- **Hand-built plurals**, the `count(n, one, many)` helper copied into each `*.messages.ts` and the `n === 1 ? ... : ...`
  inline. These become ICU plurals.
- **Mixed terms for the same concept:** `license` and `plan`, `credential` and `token`, `account` and `organization`.
  Follow the glossary.
- **Inconsistent punctuation on titles and descriptions:** a title never ends with a period; a description always does.
