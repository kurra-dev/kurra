# Content standard

The rules for every word kurra shows a person: pages, buttons, forms, errors, empty states, confirmations, notifications,
tooltips, screen reader text, and any message returned to a client such as a package manager. It is written for the
engineers and designers who write that text and for the translators who carry it into other languages.

**Status:** draft for review. **Owner:** to be assigned. **Last revised:** 2026-10-04.

Every rule here is taken from one or more of five public sources, tagged in brackets, so it can be checked and argued
with. Where the sources disagree, [the decision is recorded](#where-the-sources-disagree). Where they are silent, [the
gap is listed](#gaps-and-decisions-still-needed) instead of filled with opinion.

| Tag  | Source                                         |
| ---- | ---------------------------------------------- |
| [CS] | AWS Cloudscape (content rules on its patterns) |
| [PR] | GitHub Primer                                  |
| [AT] | Atlassian Design System                        |
| [MD] | Material Design 3 (and Material 1 where noted) |
| [MS] | Microsoft Writing Style Guide                  |

## Contents

1. [Quick reference](#quick-reference)
2. [Sources and method](#sources-and-method)
3. [Where the sources disagree](#where-the-sources-disagree)
4. [Voice and tone](#voice-and-tone)
5. [Mechanics](#mechanics)
6. [Patterns](#patterns)
7. [Applying this to kurra](#applying-this-to-kurra)
8. [Writing for translation](#writing-for-translation)
9. [Inclusive language and accessibility](#inclusive-language-and-accessibility)
10. [Terminology](#terminology)
11. [Length budgets](#length-budgets)
12. [Worked examples](#worked-examples)
13. [Review checklist](#review-checklist)
14. [Gaps and decisions still needed](#gaps-and-decisions-still-needed)

## Quick reference

If you read nothing else:

1. **Sentence case everywhere.** Capitalize only the first word and proper nouns. When in doubt, don't. [all five]
2. **Plain words, short sentences, active voice, present tense.** Read it aloud. [PR, AT, MS, CS, MD]
3. **Talk to "you".** Never "we", never "the user". [PR, MD, AT, CS]
4. **Use contractions, and never mix them with the long form.** [MD, MS, AT]
5. **Titles, labels, buttons and tooltip fragments have no end punctuation. Full sentences always do.** [PR, AT, MS, CS]
6. **No exclamation marks, ellipses, em dashes, ampersands, emoji or humor.** [all five, with the exceptions recorded
   under [where the sources disagree](#where-the-sources-disagree)]
7. **Buttons are a verb plus the object: "Delete registry".** Never "OK", "Yes", "Submit". [PR, AT, CS, MD]
8. **An error says what happened and what to do, in that order, without blame.** If you don't know the cause, don't
   invent one. [AT, CS, PR, MD, MS]
9. **Every empty, error and unavailable state has a way forward.** [PR, CS, AT, MD]
10. **State what an action will do and whether it can be undone.** Neutral, direct, never alarming. [MD, PR, CS]
11. **One message per sentence.** Don't build sentences from fragments. [MD, MS]
12. **Name things the same way every time.** One term per concept. [MS, MD, PR, CS]
13. **Never say "easy", "just", "please", "sorry" or "click".** [PR, AT, CS, MS]
14. **Don't disable the submit button.** Validate and explain instead. [AT, CS]
15. **Name the thing in link text, never "here" or "learn more".** [PR, AT, MS, MD]

## Sources and method

Read on 2026-10-04 from the live pages. Most page content came back through a summarizing fetch tool, so this document
paraphrases and does not quote.

| Source     | What was read                                                                                                                                                                                                                                                                                                                            | Limits                                                                                                                                                                                                                               |
| ---------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Cloudscape | Pattern pages: error messages, validation, empty states, disabled and read-only states, help system, unsaved changes, loading, timestamps, new-feature announcements, in-context actions, delete confirmations, table and card views, create and edit pages                                                                              | No standalone content-design or voice page exists. Component pages (button, alert, flashbar, form field, modal, popover, table) rendered no content, so button, placeholder and tooltip rules come from patterns only                |
| Primer     | The content foundation page, plus the pattern and component pages for forms, empty states, blankslate, banner, notification messaging, saving, button, confirmation dialog, loading, tooltip, progressive disclosure, data table, link, links and buttons, alt text                                                                      | The foundation page points to an internal GitHub content guide that is not public. No localization guidance                                                                                                                          |
| Atlassian  | Content foundations (language and grammar, voice and tone, inclusive writing, date and time, designing messages and its error, empty state, success, warning, info and feature-discovery pages) and 15 component usage pages                                                                                                             | No pages for terminology, localization, loading wording, confirmations, tables or permissions                                                                                                                                        |
| Material 3 | Style guide (UX writing best practices, word choice, grammar and punctuation), notifications, global writing, alt text, and the dialog, snackbar and text field guidelines, read in a browser because the pages render client-side                                                                                                       | Material 1 (m1.material.io) supplied the voice, error, empty-state, permission and data-format points tagged [MD1]. Treat those as older guidance                                                                                    |
| Microsoft  | About 50 pages: voice, top tips, capitalization, punctuation, word choice, grammar, numbers, acronyms, scannable content, bias-free and militaristic language, accessibility, global communications, and the word-list entries for terms such as ampersand, button, disable, link, master and slave, please, sorry, tooltip, unavailable | Silent on empty states, loading, toasts, forms, confirmations and general error-message structure. The person-and-pronoun page was not read. The "block list", "whitelist" and "blacklist" entries were seen only as search snippets |

## Where the sources disagree

These are the places a reasonable team could choose either way. The choice, and the reason, is recorded so it isn't
re-argued in every review.

| Topic                         | What the sources say                                                                                                                                           | Decision                                                                                                                                                                             |
| ----------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Ampersand                     | [PR, AT, CS, MS] avoid; [MD] allows it in headlines, headers and buttons when space is tight                                                                   | **Never.** Four sources, and it blocks translation and screen readers                                                                                                                |
| Em dash                       | [MD] avoid; [AT] sparingly, rewrite where possible; [MS] allowed, no spaces, don't overuse                                                                     | **Don't use.** A comma, colon, period or new sentence is always available                                                                                                            |
| Period on a one-sentence body | [MD] omit on single sentences in labels, tooltips and dialog bodies; [CS, AT, MS] complete sentences end with a period                                         | **Complete sentences end with a period**, including a one-sentence dialog or helper text. Fragments don't                                                                            |
| "We" for the product          | [AT] "We couldn't load your page" avoids blaming the reader; [MD] use caution, speaks for a company; [MS] passive avoids blame                                 | **Don't use "we".** Name the thing that acted, or use the passive: "The registry didn't respond", "That page can't be found"                                                         |
| "Sorry"                       | [AT] avoid in errors; [PR] minimize apologies; [CS] bans please and thank you; [MS] only for serious problems the product caused; [MD] avoid                   | **No apologies,** except once, when kurra lost the reader's data or work                                                                                                             |
| "Please"                      | [AT, CS, PR] avoid; [MD, MS] only to ask for something inconvenient                                                                                            | **Never**                                                                                                                                                                            |
| Disabled buttons              | [AT, CS] don't disable submit; [MD] disable a dialog's confirm action until a choice is made; [PR] a muted button must respond; [MS] avoid the word "disabled" | **Don't disable a submit or confirm button.** Validate on submit and explain. Where a control is genuinely unavailable, [say why in visible text](#unavailable-and-read-only-states) |
| Articles in short text        | [AT, CS] drop articles in buttons, labels and loading text; [MS] keep articles, "that" and "who", and include the verb, for translation                        | **Drop articles in buttons, labels and loading text** ("Create password", "Loading items"). **Keep them and the verb in sentences** ("Access is denied")                             |
| Tooltips on disabled controls | [PR] a disabled button should respond with a tooltip; [AT] no tooltips on disabled elements                                                                    | **Don't rely on a tooltip.** Put the reason in text next to the control                                                                                                              |
| Empty table cells             | [PR] blank by default, never a dash or "x"; [MS] no blank cells, use "None" or "Not applicable"                                                                | **A word when absence matters, blank when it doesn't. Never a symbol**                                                                                                               |
| Required and optional         | [PR, AT, MD] mark required; [CS] mark only optional; [MD1] mark whichever group is smaller                                                                     | **Mark the smaller group.** In most kurra forms that is optional fields, written "Optional"                                                                                          |
| Time format                   | [AT] "3:30 p.m."; [MS] "10:45 AM"; [CS] 24-hour with a UTC offset                                                                                              | **Use the locale formatter** (see [dates and times](#numbers-dates-and-times)). Show the time zone with every absolute time                                                          |
| Number ranges                 | [MD, MS] en dash; [AT] "to"                                                                                                                                    | **"to"**: "rows 1 to 4". Screen readers and translation both handle words better                                                                                                     |
| "OK"                          | [MD] acceptable to confirm a task-relevant action; [PR, AT, MD1] too vague                                                                                     | **Never.** Use the verb                                                                                                                                                              |
| Arrow for steps               | [MS] ">" between menu steps; [PR] don't; [AT] write "then"                                                                                                     | **"then"**: "Go to Settings, then Tokens"                                                                                                                                            |
| Quotation marks               | [AT] curly; [MS] straight in its own font; [AT, PR] bold, not quotes, for UI names                                                                             | **Curly punctuation** (see [mechanics](#mechanics)); **bold** for a UI element's name                                                                                                |

## Voice and tone

### Voice

kurra's reader is a competent engineer, often mid-task and sometimes mid-incident. The voice is **clear, calm and
helpful**: it gets to the point, tells the truth in proportion to its weight, and always points to a next step.

This is a synthesis of the five voices, not a new one:

- Clear but not cold, conversational but not jargon-heavy, helpful but not over-prescriptive. [PR]
- Warm and relaxed, crisp and clear, ready to lend a hand: scan first, read second. [MS]
- Inform to build trust; encourage people along the path. [AT]
- Friendly, respectful, user-focused, and trustworthy. [MD1]

### Principles

1. **Be about the reader, not the product.** Write from the reader's point of view and lead with the benefit or the
   outcome. [MD, MD1, AT]
2. **Say the important thing first.** People skim. The most useful information goes at the start of the sentence and the
   message. [MD, MS]
3. **Be concise.** If a word doesn't help, cut it. Target a seventh-grade reading level or lower. [PR, MS]
4. **Be honest about consequences.** Say what will happen and how to undo it, in neutral direct language. Don't
   misrepresent a consequence, and don't try to steer the choice. [MD, AT]
5. **Never blame the reader.** "You entered an invalid name" becomes "Enter a name". [PR, CS, AT, MS]
6. **Don't make things up.** If you don't know the cause of an error, say less rather than guess. Don't promise what
   the system can't verify, such as "our team has been notified". [AT, CS]
7. **Avoid absolutes you can't guarantee.** "Never" and "always" about your own behavior are promises. [MD1]
8. **Choose clarity over cleverness, and over consistency when they conflict.** [PR]

### Tone

The voice stays the same. The tone adapts to the reader's state of mind. [MS] Match the weight of the message to the
weight of the event.

| Moment             | Tone                                                                    | Notes                                        |
| ------------------ | ----------------------------------------------------------------------- | -------------------------------------------- |
| Routine success    | Brief, past tense, no celebration                                       | Frequent messages are the most concise. [AT] |
| Loading            | Neutral, specific                                                       | [PR, CS]                                     |
| First use, empty   | Welcoming and plain, explains what the feature is for                   | [PR, AT]                                     |
| No results         | Neutral, offers a next step                                             | [CS, AT]                                     |
| Error              | Calm, specific, never blaming. Assume the reader may be new or confused | [AT, PR]                                     |
| Warning            | Inform, don't alarm. Say what happens if they don't act                 | [AT, MD]                                     |
| Destructive action | Serious and concrete about the consequence                              | [PR, MD]                                     |

**No humor, wordplay, jokes or emoji in product text.** Humor is unsuitable in errors, loading and failure states [PR];
Atlassian reserves its "wink" for marketing and rare moments [AT]; Material says jokes are inappropriate in
notifications and warns that emoji don't translate and shouldn't soften bad news [MD]. For a gateway that decides what
may be installed, a joke in the wrong moment costs trust.

## Mechanics

### Capitalization

- **Sentence case** for titles, headings, labels, buttons, menu items, tabs, column headers, navigation and chips: "Create
  work item", not "Create Work Item". [all five]
- Capitalize **proper nouns and product names**. Common terms are lowercase: a feature is not a proper noun. [PR, MS]
- **Don't use ALL CAPS** for emphasis or as a style. [MD, AT, MS]
- Don't capitalize a spelled-out acronym unless it's a proper noun. [MS]
- Capitalize the first word after a colon in a heading. [MS]
- Names of ecosystems, vendors and tools keep their own capitalization, even if that means a lowercase first letter. If
  that would start a sentence, rewrite the sentence. [PR, MS]

### Punctuation

| Mark                   | Rule                                                                                                                                                                                                                                                                                                  | Sources            |
| ---------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------ |
| Period                 | Ends every complete sentence, including a single-sentence body, helper text or message. Omitted from titles, headings, labels, buttons, column headers, chips, links standing alone, and tooltips that are fragments. One space after it. If a link ends a sentence, the period goes outside the link | CS, AT, MS, PR, MD |
| Colon                  | Never at the end of a label or heading. Use to introduce a list or steps. Lowercase the word after a colon inside a sentence                                                                                                                                                                          | PR, MS, MD, AT     |
| Comma                  | Always the serial (Oxford) comma: "npm, PyPI, and Maven". Comma inside the closing quotation mark                                                                                                                                                                                                     | MS, AT, MD         |
| Exclamation mark       | None                                                                                                                                                                                                                                                                                                  | all five           |
| Ellipsis               | None in loading text, buttons or menu items. Use the single character only to mark truncation, with the full text available                                                                                                                                                                           | CS, MD, AT, MS     |
| Dash                   | No em dashes. Ranges use "to". Hyphens only to join compound adjectives ("system-wide update")                                                                                                                                                                                                        | MD, AT, MS         |
| Quotation marks        | Not for emphasis. Don't use them to name UI elements: use bold. Prefer curly marks and the curly apostrophe                                                                                                                                                                                           | AT, MD, PR         |
| Parentheses            | To define a term or acronym on first use, or to mark "(optional)". Not for afterthoughts: put needed information in the sentence                                                                                                                                                                      | MD, MD1            |
| Ampersand, plus, tilde | Write "and", "plus", "about". Don't use "+", "&" or "~" in place of words                                                                                                                                                                                                                             | PR, AT, CS, MS     |
| Semicolon              | Avoid. Write two sentences                                                                                                                                                                                                                                                                            | PR                 |
| Italics, bold          | Don't italicize sentences. Bold names a UI element in instructions. Avoid both for emphasis in UI text                                                                                                                                                                                                | MD, AT, PR, MS     |

### Contractions, person, voice and tense

- **Use contractions**: "can't", "doesn't", "you'll". They are easier to read and scan. Don't mix a contraction with the
  long form in the same interface ("can't" and "cannot"). Avoid awkward ones ("it'll", "there'd"). [MD, MS, AT]
- Writing "do not" is allowed where caution needs emphasis. [MD]
- **Address the reader as "you" and "your"**: "Update your profile". Don't mix "my" with "you" on one screen. First
  person ("I agree to the terms") is only for an acknowledgement the reader is making. [PR, MD, AT, CS]
- **Don't speak as "we"** (see [the decision above](#where-the-sources-disagree)). [MD]
- **Use the active voice**: "Administrators control access". Use the passive only to avoid blame, especially in errors,
  warnings and notifications: "That page can't be found." [PR, CS, AT, MS]
- **Use the present tense.** Past tense is fine for a completed action: "Upload failed", "Token created". Avoid the future
  for things that happen routinely. [CS, AT, MS, MD1]
- **Start headings and actions with a verb** where they describe a task: "Organize your to-do list". Omit articles in
  buttons, labels and action headings. [AT]
- Don't say "there is" or "there are" when a verb will do. [MS]

### Words

- **Plain words.** "Use", not "utilize"; "turn on", not "enable"; "remove", not "eliminate". Avoid jargon, idiom, slang, and
  metaphor. If you think a term is jargon, it probably is. [MS, MD1, AT, PR, CS]
- **Cut weak qualifiers**: very, quite, quickly, easily, effectively. [MS]
- **Don't claim something is easy, quick, or "just"** a step. It insults the reader when it isn't. [PR, AT]
- **Say "select" or "choose", not "click" or "tap"**, so the text works with any input device. Say "sign in", not "log in". [CS,
  MS, MD1, PR]
- **Refer to a control by its label, not its type**: "Select Continue", not "Click the Continue button". [MD1, MS]
- **Don't use "please" or "thank you".** Don't write "Success!" or "successfully". [CS, AT]
- **No directional words** such as "above", "below", "left" or "right". Say "previous", "following", "first". [CS, MS, MD, PR]
- **Use one verb for one action** across a feature. Don't alternate "Remove" and "Delete" for the same thing. [MD1, MS]
- **Don't use "disable" or "disabled"** for functionality. Use "turn off" or "isn't available". [MS]
- **Call a message a "notification"**, not a "toast" or "pop-up". [MS]

### Abbreviations and acronyms

- **Spell it out** whenever there is room. Abbreviations are hard for screen readers and for translators. [MD, MD1, AT]
- **No Latin abbreviations**: write "for example", "that is", "and so on", not "e.g.", "i.e.", "etc.". [CS, MD, AT, MS]
- **Acronyms**: use only when more common than the full term, and define on first use on a screen. Don't introduce an
  acronym you use once. Don't start a heading with one. [PR, MS, MD1]

### Numbers, dates and times

- **Use digits** for every number in UI text: "3 days", "1 version", "8 characters". Rewrite so a sentence doesn't start with a
  numeral. [AT, MD, PR, MS]
- **Commas in thousands**: 4,500. No comma in years, addresses or identifiers. Don't abbreviate with K, M or B unless space
  makes it unavoidable, and then allow room for the translated form. [AT, MD, MS]
- "Step 1 of 2", not "1/2". [AT]
- **Dates**: spell out the month: "January 12, 2028". No ordinals. Don't write "6/12/2017". [AT, MS, CS]
- **Recent times are relative** ("5 minutes ago", "In 3 days"); the exact time is available on hover or in detail. Use an
  absolute date for anything a month or more away, and for anything sensitive such as an expiry or a deadline. [PR, CS, AT]
- **Absolute times name the time zone**: "January 31, 2026, 14:32 UTC". Use ISO 8601 where a precise machine-readable
  value is the point (logs, audit data). [CS, MS, AT]
- **Elapsed time** shows every non-zero unit: "2 minutes, 24 seconds", or compact "2m 24s" in dense data. [PR]
- **Never abbreviate a unit of time in a sentence**: "seconds", not "sec". Avoid "bimonthly" and "biannual". Say "every 2
  weeks". [CS, MS, AT]
- **Don't format dates or times by hand.** Use the locale formatter so every language gets its own convention. [AT]
- In a notification that will be read later, **name the day**, not "today" or "tomorrow". [MD]

## Patterns

### Buttons and actions

- **A button is an imperative verb plus its object**: "Save preferences", "Delete repository", "Create token". One to two
  words where possible, three at most. Sentence case, no punctuation, no articles. [PR, AT, CS, MD]
- **The primary action repeats the title**: a form titled "Create distribution" ends in "Create distribution", not
  "Submit". [AT, CS]
- **Cancel is "Cancel".** If dismissing loses work, say what is lost: "Discard changes". [CS, PR]
- **Never "OK", "Yes", "No", "Submit", "Confirm", "Done", "Close" or "Continue" alone** for an action with an outcome. Name the
  outcome. A bare acknowledgement ("Got it") is allowed only where nothing happens next. [PR, MD, MD1, AT]
- **Links go places and buttons do things.** Don't use a link to trigger an action. [PR, AT]
- One primary action per view where possible. A destructive action looks destructive. [PR]

### Links

- **Link text says where it goes** and stands alone: "About user permissions", "View advisory GHSA-xxxx". Never "here",
  "click here" or a bare "learn more". [PR, AT, MS, MD1]
- **Link only the necessary words**, not the whole sentence. Don't repeat the same link text for different places on a
  page. [AT]
- If a link's accessible name differs from its visible text, the accessible name must **start with** the visible text so
  voice control works. [PR]
- Downloads state the file type and size. Open a new tab or window only if you must. [AT]

### Forms

- **Every field has a visible label.** A noun in sentence case, no colon, three words or fewer where possible:
  "Repository name". [PR, AT, MD]
- **Helper text** is short, adds something the label doesn't, and doesn't repeat it. It states the format or how the value
  will be used. [PR, AT, MD]
- **Don't use placeholders as labels or instructions.** [PR, AT] If you use one, it's an example value. [MD1]
- **Constraints before errors.** Say the format up front: "Passwords must contain at least 8 characters." Two lines
  at most. [CS, AT]
- **Mark the smaller group** of required or optional fields; for most forms that is "Optional". Required fields must also
  be marked in code, not by text alone. [PR, MD, CS, AT]
- **Validate on submit** by default, or on blur and then while the reader corrects the error. Don't validate on first visit. [PR, CS]
- **Validation text** says why the value is wrong and how to fix it, in a full sentence, inline, replacing the helper text:
  "Enter a name", "Enter a valid email address.", "Your name must be between 2 and 20 characters." [PR, CS, MD, MS]
- With three or more errors, show a summary with links to each field. Move focus to the first invalid field or the summary. [PR, CS]
- **Don't disable the submit button.** Keep it enabled and validate. [AT, CS]
- Use a single "Full name" field rather than first and last name. [AT]

### Errors

An error has up to three parts, in order: **what happened**, **why** (only if known), **what to do**.

- **Title**: informative and scannable, three to four words, sentence case, no period, not an instruction. [AT]
- **Body**: one to two sentences. The reason and the likeliest fix first, an alternative or "contact support" second. Don't repeat
  the title and don't include technical detail. [AT]
- **Be specific.** "Couldn't retrieve resources" beats "There was a problem". [PR, CS, AT]
- **Don't make up a cause.** If you don't know it, say what you do know. [AT]
- **Don't make false promises**, such as "the team has been notified", unless it's true and tracked. [CS]
- **Never show a raw machine-generated error as the message.** Put codes, counts and exception details in an expandable
  section for the reader who needs them. [CS]
- **No blame, no apology, no humor.** Use "we" never; use the passive where it avoids accusation. [PR, CS, AT, MS]
- **Keep what the reader typed**, and say so when it matters: "Your changes are still here." [MD1]
- **Repeated errors** can reveal more gradually: start short and kind, add context only if it happens again. [AT]
- A blocking error can use a dialog. A transient notification is not the place for a critical, persistent or bulk
  error. [MD1]
- **One banner at a time per page.** A critical banner has no dismiss button. Make a banner dismissible only for something
  the reader can't resolve. [PR, AT]
- **For a table or list that fails to load**: identify the problem ("Couldn't retrieve resources"), explain it, and
  offer one action, such as "Refresh" or "Contact support". Don't show this as an empty state. [CS]

### Empty states

There are three, and they say different things. Don't reuse one for another. [PR, CS, AT]

| Kind                   | Title                                                   | Body                                                                                                                         | Action                                                                               |
| ---------------------- | ------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------ |
| **First use**          | Explains why it is empty, in a welcoming and human tone | What the feature is for and how it helps, at a simpler level than the rest of the product. Brief, no repetition of the title | One primary action that starts creating the thing. Optionally a text link to a guide |
| **No results**         | "No matches" or "No results", neutral                   | How to widen the search. Name the cause if it's a filter                                                                     | "Clear filter"                                                                       |
| **Cleared on purpose** | States the achievement plainly                          | What happens next, only if useful                                                                                            | None, or a link onward                                                               |

- Titles have no end punctuation unless they are questions. [AT]
- **Always provide an action** in an empty state, and don't repeat the title or the button text in the body. [CS]
- Don't use an empty state for an error. Use an error message. [CS]
- A first-use tagline has a positive tone and conveys the purpose without looking like a button. [MD1]
- Show the count in a resource list, so zero is explicit. [CS]

### Success, information and warning messages

- **Success is optional.** If the result is already visible in the interface, don't announce it. Use it where success isn't
  obvious, such as after a copy or after creating several items. [PR]
- When you do confirm: state the action taken, and where useful the result, how to undo it, and the next step. If something
  was just created, offer a way to view it. [AT, MD]
- **No "Success!" and no "successfully".** "Policy saved" is complete. [AT]
- **Prefer inline confirmation to a toast.** Toasts have accessibility problems. [PR] A transient message that disappears
  must also appear near the action as a persistent label: change "Save" to "Saved". [MD]
- A transient message is one short line with at most one action. Offer "Undo" where the action can be reversed. A dismiss
  action is unnecessary because the message goes away on its own. Don't put an icon, styled text or an inline link in it. [MD]
- **Warnings come before the action.** Say the reason, how to act, and what happens if they don't. Inform, don't alarm.
  Three to four words in the title. A warning for something that already happened is an error. [AT]
- **Information** gets to the point and says why it matters. It doesn't require action. [AT]
- **Announce new things by their benefit**: "Find your work faster", not "New search". [AT]

### Loading and progress

- **A noun phrase for what is loading**, specific, with no article, no end punctuation, no ellipsis: "Loading status checks".
  Not "Loading". [PR, CS]
- **Show nothing under about a second.** For one to three seconds use an indeterminate indicator; for three to ten use a
  determinate one if you can; beyond ten, add context and let the work continue in the background. [PR, AT]
- Use **one spinner per page** and always give it a label. [AT]
- **Progress text states state**: "5 of 10 files uploaded", not "Files uploading". [AT]
- Reuse the trigger's own words: a button "Transfer issue" becomes "Issue transfer in progress", not "Moving the issue". [PR]
- Screen readers should hear the result of filtering: "5 items match the filter". [PR]

### Confirmations and destructive actions

- **Title: a specific question**, sentence case, under five words, naming the action and object: "Delete repository?", "Discard
  changes?". Never "Are you sure?" or "Confirm action". [PR, MD]
- **Body: the consequence, the thing affected, and whether it can be undone**, in neutral direct language: "This will
  permanently delete the repository and all of its commit history. You can't undo this." A bare "can't be undone" with
  no detail is weak. [PR, CS, MD]
- **Buttons: the verb and object, and "Cancel".** Two actions at most. The destructive one is styled as destructive. [PR, CS, MD]
- **For irreversible, high-impact actions, ask the reader to type the resource name** or a confirmation word, and
  list the consequences. The typed text is localized. [CS]
- **Confirm leaving only when there are unsaved changes**: title "Leave page", buttons "Cancel" and "Leave". [CS]
- Don't add a "Learn more" action to a dialog: it takes the reader away from the decision. Give the information before the
  dialog or inline in it. [MD]
- **The reader should be able to understand the choice from the title and the button alone.** [MD]

### Unavailable and read-only states

- **Don't disable submit buttons.** Validate and explain instead. [AT, CS]
- If an action really is unavailable, **say why in visible text** next to it, not only in a tooltip. One sentence for what and
  why; a second only if it clarifies the next step. [CS, AT]
- **Say what's needed and how to get it**: the permission, the role or person who can grant it, or the condition to meet.
  Provide feedback whenever a permission is denied. [MD1, CS, AT]
- Write "isn't available", not "disabled", "unavailable" or "grayed out". [MS]
- Distinguish _disabled_ (the reader must do something to enable it) from _read-only_ (they can see but not edit). [CS]
- **Hide an unavailable item** only if it is redundant and has no explanation to give. [CS]
- A plan or entitlement limit is information, not an alarm. Say what is limited and what still works. [AT, MD]

### Tooltips and help

- **Keep tooltips minimal** and text-only. They name an icon button, show a shortcut, or show the full text of truncated content.
  [PR, AT, MS]
- **A tooltip never repeats the visible label and is never the only place a fact appears.** Don't put critical information in
  one. If you can't add helpful information, don't use one. [PR, AT, MS]
- A tooltip fragment has no period; a tooltip that reads as a full sentence has one. [MS, AT]
- **Layer help in three tiers**: small (the interface text), medium (a help panel), large (documentation). Answer "What is
  this?", "Why do I care?", and "How do I decide?" [CS]
- Use progressive disclosure: reveal detail as the reader looks for it. Don't put a paragraph in a tooltip. [MD, MS, PR]

### Tables and data

- **Column headers** are short, specific nouns in sentence case: "Group" or "Employee", not "Name". Don't put links or buttons
  in a header. [MS, PR, AT]
- **Don't form a sentence** from a header plus a cell. It breaks translation. [MS]
- **One data type per column.** Right-align numbers. Keep cells to one line. [PR, MS]
- **Truncate only as a last resort**, prefer wrapping, and give the full text in a tooltip or detail. [PR, AT]
- **Absence**: write "None" or "Not applicable" where it carries meaning, leave the cell blank where it doesn't, never a
  dash, "x" or other symbol. [MS, PR]
- **Plurals**: "1 linked pull request", "0.5 inches". Never "(s)". [PR, MS]
- **Selection counts**: "2 selected", not a comma list. [PR]
- **Row actions are labeled uniquely**: "Edit component 3". [AT]
- Say how many results there are, and how many are shown if truncated. [CS]

### Outbound messages: email and push

- **Be about the reader**: precise, timely, actionable, relevant. Give an easy way to opt out. Never use them for
  advertising. [MD]
- Put the most important information first, then a specific next action. Don't spend space on the product name. [MD]
- Avoid dynamic text in titles, which breaks length limits when translated. Put it in the body. [MD]
- Name the day of the week, not "today" or "tomorrow". Don't interrupt onboarding. [MD]

## Applying this to kurra

kurra is a caching gateway for package registries that decides what may be installed. That makes some of the general rules
matter more. The points below are **applications** of the sources to that context, not rules taken from them, and are
marked as such.

1. **Say who decided and why.** A reader whose build just stopped wants the rule that stopped it. Name the policy or
   advisory, in the reader's words. This applies "inform to build trust" [AT] and "don't make up a reason" [AT].
2. **State what is known, not what is hoped.** "No known advisories" is a statement of fact; "safe" is a promise. Don't
   write "safe", "secure", "clean" or "protected" about a package. This applies "avoid absolutes" [MD1], "don't misrepresent
   consequences" [MD] and "don't make false promises" [CS].
3. **Always give the way forward.** For a blocked package: what to use instead, who can review the decision, and how to ask.
   No dead ends. [AT, PR, CS]
4. **Messages returned to a client are product copy.** The text a package manager prints in a terminal is read under stress and
   often in isolation. Lead with the outcome in plain words, include the verb ("Access is denied", not "Access denied" [MS]),
   and keep codes and raw detail after it, not instead of it. [CS, MS]
5. **Audit and log text is precise on purpose.** Use exact timestamps with a time zone, in ISO 8601 where machine-readable
   data is the point. [AT, CS]
6. **Security copy is proportionate.** State the risk, its scope, and the action. Don't use fear: "3 versions match a critical
   advisory" informs; "Danger! Critical vulnerabilities detected!" alarms. [MD, AT]
7. **Avoid militaristic metaphors** in security writing, such as "kill chain", "blast radius" and "locked down". Use "impact",
   "address", "secured". [MS]

## Writing for translation

Everything on screen is a message that will be translated, machine translated, or both. Text that is easy to translate
is also easy to read. [MD, MS]

1. **Write short, simple sentences.** Other languages average about 1.5 times longer than English, so a short English
   string can overflow when translated. [MD]
2. **Write one message per sentence.** Never assemble a sentence from fragments or around a variable or link. Word order
   differs by language. Don't write a list whose items complete an introductory fragment, and don't expect a table header and a cell to read as
   a sentence. [MS, MD]
3. **Keep articles, "that" and "who", and include the verb** in sentences, so the grammar is explicit: "Access is denied". [MS]
4. **Repeat the noun instead of using "it" or "this".** Don't start a sentence with "this" or "that" unless a noun follows
   immediately. Pronouns are especially risky in small, disconnected strings and in languages with grammatical gender. [MD]
5. **Avoid idiom, colloquial and polite filler.** "Under the hood", "heads up", "piece of cake", "please" and "sorry" don't survive
   translation. [MD, MS, AT]
6. **Avoid words that are both noun and verb** in the same string or screen, such as "filter", "change", "post" or "file". If
   a word is ambiguous, say so in the message description. [MD, MS]
7. **Avoid abbreviations and acronyms.** If one is necessary, explain it in the description. Machine translation can mistranslate
   acronyms that are also words. [MD, MS]
8. **Add a description for the translator** whenever a message could be misread: the screen it appears on, the meaning of an
   ambiguous word, the length limit. [MD]
9. **Don't hardcode numbers, dates, times or plural forms.** Use the formatter and plural rules of the i18n library so each
   language follows its own. Don't write "(s)". [AT, MS]
10. **Translate the confirmation text too**, including text a reader must type to confirm. Raw machine-generated error text need not be
    localized. [CS]
11. **Use no directional words.** "Left" and "right" break in right-to-left layouts. [MD1, CS, MS]
12. **Reduce technical jargon.** Technical terms don't always translate. Describe things simply, and sometimes literally. [MD]
13. **Avoid references that only make sense locally**: holidays, currencies, place names, provider names. If one is needed, flag it
    for the translator. [MD]
14. **Avoid dynamic text in short titles.** Put variables in the body where there is room. [MD]
15. **Leave room.** Don't rely on a string being short to fit a layout, and never assume a word fits in a fixed width. [MD, MS]

In this codebase, messages go through the i18n library described in [src/lib/i18n/README.md](src/lib/i18n/README.md): one
macro call per sentence, named placeholders, plural rules in the message, and a translator comment for a "message
description". Implementation note, not from the five sources: the message syntax treats a straight apostrophe before a brace as
an escape character, so write curly apostrophes in messages.

## Inclusive language and accessibility

### Language

- **Use "they"** for an unspecified person. Don't write "he or she" or "s/he". Avoid gendered terms: "chair", not "chairman". [PR, AT, MS, MD1]
- **Put people first** ("people with disabilities") unless you know the community's preference. Don't write "suffers from", "handicapped",
  "impaired" or "special needs", and don't invent euphemisms such as "differently abled". "See" and "view" are fine. [AT, MS]
- **Use neutral technical terms**: "primary" and "replica" (or "secondary") rather than "master" and "slave". "Allow list" and "block list",
  not "whitelist" and "blacklist". "Stop responding", not "hang". [MS]
- **No slang, no culture-specific references, no profanity.** [PR, MS]
- Don't use "easy" or "simple" to describe a task for the reader. [AT, PR]
- Be specific about groups and avoid generalizations. [AT, MS]

### Accessible text

- **Accessible names are copy.** Make them succinct, specific, and consistent for the same control everywhere. Omit the control type
  ("Search", not "Search field") and describe what it does, not how it looks. [MD1, PR]
- The accessible name of a control **contains its visible label**. [PR]
- **Don't say how to operate it** ("click", "tap", "swipe"). Write "select". [CS, MS, MD1]
- **Don't rely on color, position or sound alone.** Don't write "the red row" or "the button on the right". [AT, MS]
- **Spell out "and", "plus" and "about"**, because screen readers skip special characters. For symbol-only buttons, describe the
  meaning in the accessible name. [MS]
- **Replace ">" in a path with "then"** so it reads aloud correctly. [AT]
- **Alt text** describes the meaning and context of an image, not its details; about 140 characters at most. Don't begin "image of" or
  "button". Don't repeat the caption. Leave it empty for a decorative image. Use the same word as the caption. [MD, PR]
- **Announce changes**: errors, loading results and refreshes reach assistive technology through live regions, with one
  announcement per update. [PR, CS, AT]
- **Heading levels carry structure**, not formatting. Each heading describes its section, so people moving by heading can
  follow the page. [MS, AT]
- Keep message titles concise for people who zoom in. Avoid noisy alert roles for banners. [AT]

## Terminology

The sources agree on a short list of principles and give no ready-made vocabulary for kurra. [MS, MD1, PR, CS, AT]

- **One term per concept, and one concept per term.** If you mean the same thing, use the same word. [MS, PR, MD1]
- **Match the trigger's words.** The text that reports a result reuses the label that started it. The last breadcrumb matches the page
  title. The delete verb matches the product's own term. [PR, CS]
- **Avoid words that are both noun and verb**, and words with two meanings in the same context. [MD, MS]
- **Prefer the familiar word**: "symbol", not "glyph". [MS]
- **Clarity beats consistency** when keeping a term would confuse. [PR]
- **Define a term where it first appears on a screen**, in a clause: the term, then a plain explanation. Not in a footnote. [MD1, MS]
- **Use one source of truth.** A term's name, definition, and the words it replaces live in one place that engineering,
  design and translators all read. [MS, AT]

The product vocabulary is not decided in this document. The [decisions needed](#gaps-and-decisions-still-needed) include a
glossary owner and a list of the terms to settle first.

## Length budgets

These come from the sources and are numeric. Where a source gives none, the budget is left out.

| Element                                                | Budget                                         | Source |
| ------------------------------------------------------ | ---------------------------------------------- | ------ |
| Reading level                                          | Seventh grade or lower                         | PR     |
| Form label                                             | 3 words or fewer                               | PR     |
| Dialog title                                           | Under 5 words                                  | PR     |
| Dialog button                                          | 1 to 3 words                                   | PR     |
| Button or empty-state action                           | 1 to 2 words                                   | AT     |
| Error, success or warning title                        | 3 to 4 words                                   | AT     |
| Message, empty-state or help body                      | 1 to 2 sentences                               | AT     |
| Inline message                                         | 5 lines or fewer                               | AT     |
| Constraint (helper) text                               | 2 lines or fewer                               | CS     |
| Transient message                                      | 1 line (2 on a small screen), at most 1 action | MD     |
| Dialog actions                                         | 2 at most                                      | MD     |
| Banners                                                | 1 per page, at most 2 actions                  | PR     |
| Bulleted list                                          | 2 to 7 items (Atlassian: 6 at most)            | MS, AT |
| Paragraph                                              | 3 to 7 lines                                   | MS     |
| Alt text                                               | 140 characters                                 | MD     |
| Push notification title, collapsed body, expanded body | Under 29, 40 and 80 characters                 | MD     |
| SMS                                                    | Under 160 characters (134 non-Latin)           | MD     |
| Exclamation marks                                      | 0                                              | all    |

**Timing for waiting indicators:** none under about 1 second; indeterminate for 1 to 3 seconds; determinate for 3 to 10 if
the progress is known; over 10 seconds add context and let the work run in the background. [PR, AT]

## Worked examples

Illustrative only. Product terms in them are placeholders and not decisions. Each shows the parts, so they can be copied as
shapes.

**Error, load failure** [AT, CS, PR]

> **Couldn't load packages**
> The registry didn't respond. Check that it's running, then try again.
> `Try again`

**Validation, inline** [CS, PR, MD]

> Label: **Upstream URL**. Helper text: `Include the protocol, for example https://registry.example.com.`
> Error (replaces the helper): `Enter a URL that starts with https://.`

**Empty, first use** [PR, AT]

> **No packages yet**
> Packages appear here after a client first requests one through this registry.
> `Connect a client`

**Empty, no results** [CS]

> **No matches**
> Nothing matches your search. Try a different name or clear the filter.
> `Clear filter`

**Permission** [CS, AT, MD1]

> **You need access to view roles**
> Viewing roles needs the `roles:read` permission. Ask an organization owner to grant it.

**Unavailable action, next to the control** [CS]

> `Delete registry` isn't available. It needs the `registries:admin` permission.

**Destructive confirmation** [PR, CS, MD]

> **Delete registry?**
> This permanently deletes example-npm and its 1,204 cached packages. You can't undo this.
> Type `example-npm` to confirm.
> `Delete registry` `Cancel`

**Success, inline** [AT, PR]

> `Token revoked` with `Undo` where the action is reversible. Not "Token successfully revoked!".

**Loading** [PR, CS]

> `Loading packages`

**Blocked, returned to a client** (an application, see [above](#applying-this-to-kurra)) [CS, MS, AT]

> `Access is denied: lodash 4.17.20 is blocked by policy because of advisory GHSA-xxxx-xxxx-xxxx. Use 4.17.21 or later, or ask an administrator to review the decision.`

## Review checklist

- [ ] Sentence case. No exclamation mark, ellipsis, em dash, ampersand, emoji or humor.
- [ ] Contractions, used consistently. No "please", "sorry", "easy", "just", "click", "successfully".
- [ ] Complete sentences end with a period; titles, labels, buttons and chips don't.
- [ ] "You", not "we" or "the user". Active voice, or passive only to avoid blame.
- [ ] Buttons are a verb plus the object. No "OK", "Yes", "Submit", "Confirm", "Done" or "Continue" alone.
- [ ] Every error says what happened and what to do, doesn't blame, and doesn't invent a cause.
- [ ] Every empty, error and unavailable state offers a way forward.
- [ ] Destructive actions name the object, the consequence, and whether it can be undone.
- [ ] The submit button isn't disabled. Any unavailable control says why, in visible text.
- [ ] Links name their destination. No "here" or "learn more" on its own.
- [ ] Terms match the glossary. One term per concept, one verb per action.
- [ ] One message per sentence. No fragment assembly, no "(s)", no hand-built plurals, dates or numbers.
- [ ] No directional words, no idiom, no unexplained abbreviation, no ambiguous pronoun. A translator comment where a word is ambiguous.
- [ ] Accessible names are specific, omit the control type, and contain the visible label.
- [ ] Within the length budgets.
- [ ] Read it aloud, then read it as someone who has never seen the product and is in a hurry.

## Gaps and decisions still needed

**The sources are silent on these.** Decisions are needed, and shouldn't be invented in review.

| Gap                                        | Why it matters                                                                                                                                                                                                                                                                                                                                                                              |
| ------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **Product vocabulary**                     | The sources say how to choose terms, not which ones. A named owner needs to decide the names of kurra's core concepts and the decision outcomes a package can have, and record the words each one replaces. Candidate questions: whether the term for a caching registry should imply a full copy, what to call a security decision, and which internal words should never reach the screen |
| **Byte and size units**                    | None of the sources say whether to write KB or KiB, or how to round                                                                                                                                                                                                                                                                                                                         |
| **Typed confirmation wording**             | Cloudscape types the resource name or "confirm"; Primer and Microsoft are silent                                                                                                                                                                                                                                                                                                            |
| **Toast versus inline**                    | The sources discourage or constrain transient messages, but none settles which of kurra's confirmations are inline                                                                                                                                                                                                                                                                          |
| **Optional versus required marking**       | A per-form call, since the sources split                                                                                                                                                                                                                                                                                                                                                    |
| **Client-facing and API message format**   | The sources cover interface text. A decision is needed on how a message, a stable code and a link are laid out in a terminal or an API response                                                                                                                                                                                                                                             |
| **Email and outbound message voice**       | Only Material gives numeric limits, and only for push and SMS                                                                                                                                                                                                                                                                                                                               |
| **Anything the five sources didn't cover** | Quotas and limits, onboarding, tables' counts and truncation, permission wording beyond the patterns above                                                                                                                                                                                                                                                                                  |
| **Ownership and change process**           | Who decides, how a rule is added, and how this document is versioned                                                                                                                                                                                                                                                                                                                        |
| **Enforcement**                            | Which rules can be linted (banned words, punctuation, "OK" buttons, hand-built plurals, "click", directional words) and which need review                                                                                                                                                                                                                                                   |

**Limits of this document.** It was assembled from page summaries, not from copies of the sources, and Material 1 supplied a
few points. It should be re-verified against the live pages before it is treated as final.
