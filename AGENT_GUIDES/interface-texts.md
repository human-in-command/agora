# Interface Texts: Labels, Translations and Formats

How the interface speaks French and English.

- **Every label is a key of `web/js/i18n-pure.js`**, present in both `fr` and `en`. CI refuses a key missing from one catalog, or used by a screen and absent from both.
- **No sentence written in a screen module**: call `tp(key, values)`, or `tn(base, n)` when the text agrees with a count. Zero is singular in French and plural in English: `tn` handles it.
- **The server sends a code, the screen writes the sentence.** Never recognize a sentence sent by the server in order to translate it ([axiom 4](axioms.md#the-model)).
- **Dates, durations and numbers** go through `web/js/formats-pure.js`.
- **A language change emits `odea:lang`**: a screen re-renders its texts without a reload.
- **Use the words the user sees**, the same everywhere: the [glossary](../docs/reference/glossary.md) settles them.
