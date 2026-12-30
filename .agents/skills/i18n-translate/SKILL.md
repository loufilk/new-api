---
name: i18n-translate
description: Translate New API UI copy, repair missing i18n keys and check all seven locales.
---

# New API translations

Work from `web/`. Confirm the English key at the call site. Preserve `{{variable}}` names and check layout. For any write, including one key, use the [update template](references/update.md) for en, zh, zh-TW, fr, ja, ru and vi. Keep the flat `translation` map sorted.
Use [missing keys](references/missing.md) or [untranslated values](references/untranslated.md) only for audits. Finish with `bun run i18n:sync` and inspect `src/i18n/locales/_reports/_sync-report.json` and the diff.
