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

## Review notes for the lawyer

These are questions for the reviewing lawyer. They are not final text.

### 1. Alcohol and tobacco advertising (NATA Act)

**Question.** May Spotto show, sell or carry advertising, sponsored slots,
boosts, promotions or vendor offers for alcohol or tobacco products, their
brands or their makers, anywhere in Spotto: the app, the spotto.app website,
vendor listings, boosted spots, emails and push notifications?

**Our understanding, to be confirmed.** The National Authority on Tobacco and
Alcohol Act, No. 27 of 2006, section 35, bans alcohol and tobacco advertising
in any medium, including websites and in-app ads, not only social media and
broadcast. As read from the Act on documents.gov.lk on 2 January 2027:

- s.35(1): a person must not publish, cause to be published or authorise the
  publication of a tobacco or alcohol advertisement.
- s.35(4): an "alcohol advertisement" or "tobacco advertisement" is any
  writing, still or moving picture, sign, symbol or other visual or audible
  content that promotes, or is meant to promote, drinking or smoking, the
  purchase or use of the product, or its brand, trade mark or maker's name.
  The definition is not limited to any medium.
- s.35(2): narrow exceptions, such as the brand on the product or its pack,
  price notices to distributors, in-store notices of a prescribed size,
  publications and broadcasts from abroad not aimed mainly at Sri Lanka, and
  health or educational material in the public interest.
- s.35(3): an offence, with a fine of up to two million rupees on summary
  trial before a Magistrate.
- s.36: limits on using alcohol or tobacco brand names in connection with
  educational, cultural, social or sporting events. s.37 also deals with
  sponsorship; please confirm its scope. Both matter for sponsored events and
  quests.
- s.45: an "alcohol product" is a beverage with 1% or more alcohol.

**Amendments.** The NATA (Amendment) Act, No. 3 of 2015 replaced s.34 and added
s.34A (health warnings on packs) and added a definition to s.45. It did not
change s.35. We found no later amendment to s.35. Please confirm that, and
whether any regulations or NATA guidance under the Act affect online
platforms.

**Points to advise on.**

1. Paid advertising, sponsored slots and boosts for alcohol or tobacco brands
   or products. We assume these are banned and plan to refuse them.
2. Listings of bars, pubs, wine shops and restaurants that sell alcohol: is
   showing the business name, photos, a menu or a price list that includes
   alcohol an "alcohol advertisement"?
3. Vendor offers and deals on alcohol, such as a happy hour. The Terms of Use,
   section 1, already says "Some offers, such as those for alcohol, are only
   for people who are 18 or older". If such offers count as advertising, that
   line and the feature need to change.
4. Events or quests sponsored by, or named after, alcohol or tobacco brands
   (s.36).
5. Whether Spotto, as the platform that shows a vendor's content, can be the
   person who "causes to be published" an advertisement, and what checks it
   needs to have.

**If confirmed.** Keep the draft clause at the end of section 8 of the Vendor
Terms, adjusted to the advice. Any change to how the app or admin panel
handles ads and offers is a separate piece of work, not part of these drafts.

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
