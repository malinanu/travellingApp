# Legal documents

These files are the source text of Spotto's traveller **Terms of Use**
(`terms.md`), **Privacy Policy** (`privacy.md`) and **Vendor Terms**
(`vendor_terms.md`). They were rewritten in December 2026 to cover the data
protection laws of Sri Lanka (PDPA No. 9 of 2022, as amended by Act No. 22 of
2025), the EU (GDPR), the UK (UK GDPR and the Data Protection Act 2018, as
amended by the Data (Use and Access) Act 2025), the US states with privacy
laws (California CCPA/CPRA and the others listed in the policy), Japan (APPI),
Australia (Privacy Act 1988) and Russia (Federal Law No. 152-FZ).

**They are drafts. A lawyer must review them before they are published.**

## Where the text lives

| Place | What it is |
| --- | --- |
| `docs/legal/*.md` | The source. Edit here first. |
| `app/assets/legal/terms.md`, `privacy.md` | Copies shipped inside the app. The sign-up screen shows these only when nothing is published yet or the server can't be reached. A test fails if they differ from the source. |
| `server/.../migrations/215_legal_data_protection.sql` | Puts all three in as **unpublished drafts** in the admin panel (Help centre & legal), as the next version of each. It skips a type that already has a draft, so nothing an admin is editing is overwritten. |

## Steps before publishing

1. Fill every `[bracketed]` placeholder: company legal name, registration
   number, registered address, representative director, privacy contact,
   hosting region, retention periods, the Data Protection Authority's address,
   the EU and UK representatives, the liability cap in LKR.
2. Make sure the `privacy@spotto.app` mailbox exists and is read.
3. Have a lawyer review all three documents, in particular the Russia
   section (12.7), which must not be published until the data localisation
   question in the review notes is settled.
4. Publish each document from the admin panel. Publish before releasing an
   app build that contains these copies, so new users read the reviewed text.

## Sign-up consent in the app

The agree box at sign-up stays locked until the user has opened both the
Terms of Use and the Privacy Policy and scrolled each to the end. The box
reads: "I agree to the Terms of Use, have read the Privacy Policy and am 16 or
older". The server records the Terms version as accepted
(`users.accepted_terms_version`, `legal_acceptances`) and the Privacy Policy
version as seen (`users.privacy_seen_version`, `users.privacy_seen_at`,
`legal_acceptances` with doc type `privacy`, source `signup`). A version that
isn't the published one is not recorded, so the user is asked again later.

Accounts made with Google or Apple sign-in get the "We've updated our Terms"
prompt on their next launch. Its Accept button now also unlocks only after
the published version has been read to the end.

## Keeping the copies in step

After editing a source file:

```sh
cp docs/legal/terms.md docs/legal/privacy.md app/assets/legal/
```

If the migration hasn't been deployed yet, also regenerate its document
bodies from the source files so the drafts match.
