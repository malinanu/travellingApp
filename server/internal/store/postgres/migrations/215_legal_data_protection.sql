-- Legal text for data protection laws (Sri Lanka PDPA No. 9 of 2022 as
-- amended by Act No. 22 of 2025, EU GDPR, UK GDPR and DPA 2018, US state
-- privacy laws, Japan APPI, Australia Privacy Act 1988, Russia 152-FZ) and
-- the record of which Privacy Policy version a user saw at sign-up.
--
-- The text is added as a DRAFT of each document, never published: an admin
-- fills the [bracketed] placeholders, has it reviewed by a lawyer and
-- publishes it from Help centre & legal. Nothing is added for a type that
-- already has a draft, so an admin's work in progress is never replaced.
-- Source: docs/legal/*.md (29 Dec 2026).

-- The Privacy Policy version a user opened and scrolled to the end of
-- before ticking the sign-up box. The policy is read, not accepted, so it
-- never triggers the "we've updated" prompt; every record also goes in
-- legal_acceptances (doc_type 'privacy', source 'signup').
ALTER TABLE users ADD COLUMN IF NOT EXISTS privacy_seen_version INT;
ALTER TABLE users ADD COLUMN IF NOT EXISTS privacy_seen_at TIMESTAMPTZ;

INSERT INTO legal_documents (id, doc_type, version, title, body, change_note, updated_by)
SELECT 'legal_dp2027_terms', 'terms', COALESCE(max(version), 0) + 1, 'Spotto Terms of Use', $legal$These terms are an agreement between you and **[Company legal name]** ("Spotto", "we", "us"), a company registered in Sri Lanka, for your use of the Spotto app, website and services ("Spotto"). Please read them in full, together with the **Privacy Policy**, which explains how we handle your personal information. We ask you to open both and scroll to the end before you create an account.

By ticking the box at sign-up, or by accepting a new version when we ask, you confirm that you have read and agree to these terms, that you have read the Privacy Policy, and that you are 16 or older.

## 1. Who can use Spotto

- You must be **16 or older**. If you are under the age of majority where you live, you confirm that a parent or guardian has agreed to these terms for you.
- Some offers, such as those for alcohol, are only for people who are 18 or older, or older where the local law says so.
- You may only have one personal account, and the details you give us must be true and kept up to date.

## 2. Your account

You are responsible for what happens with your account. Keep your password private, use two-step sign-in if you can, and tell us straight away at [support@spotto.app](mailto:support@spotto.app) if you think someone else has used it. If you sign in with Google or Apple, their terms also apply to that sign-in.

## 3. What Spotto does

Spotto helps you find places, deals and things to do, plan trips with others, collect loyalty stamps, book or reserve with businesses and ask an AI guide for ideas. Features can change as we improve Spotto, and some features may not be available everywhere.

## 4. Businesses, deals and bookings

- Places, deals and bookings are provided by independent businesses, not by Spotto. The business is responsible for its products, services, prices, safety and for honouring a deal or booking as described.
- A deal can be used only within its own terms, such as dates, times, limits and one use per person. A business may refuse a deal that has expired, has been used up or is used in breach of its terms.
- If something goes wrong with a business, tell the business first. If you cannot resolve it, contact us and we will try to help, but we are not a party to your contract with the business unless we say so.
- Cancellation and refund rules for a booking are shown before you confirm it.

## 5. Payments

When you pay through Spotto, payments are handled by our payment providers, PayHere and PayPal, under their own terms. Prices are shown before you pay, including any fees. If a payment is taken in error or a business cancels a paid booking, we will arrange a refund in line with the booking's rules and the law.

## 6. AI guide and recommendations

The AI guide and AI search use automated systems, including Google's Gemini models, to suggest places and answer questions. Their answers can be incomplete or wrong. Check important details, such as opening hours, prices, entry rules, health and safety information and travel advice, with the business or an official source before you rely on them. Do not use the AI guide for medical, legal, financial or emergency advice.

## 7. Your content

- You keep ownership of the reviews, photos, trip notes and other content you add. You give Spotto a non-exclusive, worldwide, royalty-free licence to host, show, adapt and share that content in Spotto and to promote Spotto, for as long as it is on Spotto. Public reviews and photos are shown under your display name.
- Only post content that is true, that you have the right to share and that is based on your own experience. Do not post fake reviews, reviews you were paid for without saying so, or content that is unlawful, hateful, harassing, sexually explicit, misleading or that shares other people's personal information without their permission.
- We may remove content that breaks these terms or the law. You can report content in the app.

## 8. Using Spotto fairly

Do not:

- misuse deals, create several accounts, or share or resell codes;
- scrape, copy or collect data from Spotto, including other users' details, by automated means;
- try to break into, overload, test the security of or reverse engineer Spotto without our written permission;
- use Spotto to send spam or for any unlawful purpose;
- share another person's location or add someone to a trip group without their agreement.

## 9. Location and trip groups

Some features use your location, with your permission. If you turn on location sharing in a trip group, other members of that group can see your live location until you turn it off. Only share with people you trust.

## 10. Spotto's rights

Spotto, its name, logo, design and software belong to us or our licensors. We give you a personal, non-transferable right to use the app for your own non-commercial purposes under these terms.

## 11. Suspending or closing accounts

You can stop using Spotto and delete your account at any time in Profile > Privacy. We may suspend or close an account, or remove content, if you break these terms, misuse deals, put other people at risk or if the law requires it. We will tell you why unless the law or safety prevents it, and you can ask us to review the decision.

## 12. Our responsibility to you

- We work to keep Spotto available and accurate, but we cannot promise that it will always be available, error-free or that information from businesses or the AI guide is complete or up to date.
- To the extent the law allows, Spotto is not responsible for losses that were not foreseeable, for losses caused by a business or another user, or for indirect losses such as lost profits or opportunities. Where the law allows us to limit our liability, our total liability to you is limited to the greater of the amount you paid Spotto in the 12 months before the claim or **[LKR amount]**.
- **Nothing in these terms limits or excludes** liability for death or personal injury caused by our negligence, for fraud, or any other liability or consumer right that cannot be limited or excluded by law. This includes your rights under consumer protection laws such as Sri Lanka's Consumer Affairs Authority Act, consumer laws of the European Union and the United Kingdom, the Australian Consumer Law, Japan's Consumer Contract Act and the consumer laws of US states.

## 13. Privacy

How we collect and use personal information is explained in the **Privacy Policy**, which also explains your rights under the data protection laws of Sri Lanka, the European Union, the United Kingdom, the United States, Japan, Australia, the Russian Federation and other countries.

## 14. Changes to these terms

We may update these terms when Spotto or the law changes. Each version has a number and date. If a change is significant, we will tell you in the app or by email before it takes effect, and the app will ask you to read and accept the new version. If you do not agree, you can stop using Spotto and delete your account.

## 15. Law and disputes

These terms are governed by the laws of Sri Lanka, and the courts of Sri Lanka can hear disputes about them. If you are a consumer living in another country, you also keep the protection of the mandatory laws of that country and can bring a claim in its courts. Before starting a formal claim, please contact us so we can try to resolve the issue.

## 16. General

If any part of these terms cannot be enforced, the rest still applies. If we do not enforce a right straight away, we can still enforce it later. You may not transfer these terms to someone else. We may transfer them to a company that takes over Spotto, and we will tell you if we do.

## 17. Contact

[support@spotto.app](mailto:support@spotto.app), or by post to **[Company legal name], [registered address], Sri Lanka**.
$legal$,
       'Updated for the data protection laws of Sri Lanka, the EU, the UK, the US, Japan, Australia and Russia.', 'seed'
FROM legal_documents WHERE doc_type = 'terms'
HAVING NOT EXISTS (SELECT 1 FROM legal_documents WHERE doc_type = 'terms' AND published_at IS NULL)
ON CONFLICT DO NOTHING;

INSERT INTO legal_documents (id, doc_type, version, title, body, change_note, updated_by)
SELECT 'legal_dp2027_privacy', 'privacy', COALESCE(max(version), 0) + 1, 'Spotto Privacy Policy', $legal$This policy explains what personal information Spotto collects, why, who it is shared with, how long it is kept and the rights you have. It covers the Spotto app for iPhone and Android, the Spotto Vendor Portal, the spotto.app website and our emails and notifications (together, "Spotto"). Section 12 adds the details that the laws of particular countries require.

Please read it in full. We ask you to open it and scroll to the end before you create an account.

## 1. Who we are

Spotto is operated by **[Company legal name]**, a company registered in Sri Lanka under number **[registration number]**, with its registered office at **[registered address]**, Sri Lanka ("Spotto", "we", "us"). Our representative director is **[name]**.

We are the controller of the personal information described in this policy (in Japan, the "business operator handling personal information"; in Russia, the "operator").

- **Privacy contact and data protection officer:** **[name or role]**, [privacy@spotto.app](mailto:privacy@spotto.app)
- **General support:** [support@spotto.app](mailto:support@spotto.app)
- **Business partners:** [partners@spotto.dev](mailto:partners@spotto.dev)
- **Representative in the European Union (GDPR Article 27):** **[name and address, once appointed]**
- **Representative in the United Kingdom (UK GDPR Article 27):** **[name and address, once appointed]**

## 2. Who can use Spotto

Spotto is for people aged **16 or older**. We do not knowingly collect personal information from anyone under 16. If you believe a child under 16 has an account, write to [privacy@spotto.app](mailto:privacy@spotto.app) and we will delete it. Some offers, such as ones for alcohol, are shown only to people who confirm they are 18 or older.

## 3. What we collect

### Information you give us

- **Account details:** your name, email address and password (stored only as a secure hash). If you sign in with Google or Apple, we receive your name, email address and an account identifier from them. You can add a profile photo and a phone number, which we verify with a one-time code.
- **Two-step sign-in:** if you turn it on, the secret used to check your codes, stored encrypted.
- **Travel and taste preferences:** your home country, travel style, interests and, if you choose to answer, food preferences such as vegetarian, vegan, halal, no beef, no pork or gluten-free. Food preferences are optional. Some of them can suggest your religion or a health need, which several laws treat as sensitive. We use them only to filter and rank food places for you, and you can remove them at any time in your profile.
- **Trips and groups:** trips you plan, their stops, notes and feedback, and the people you invite to them.
- **Things you post:** reviews, ratings, photos, "vibe" check-ins and reports about content. Reviews and review photos are public in Spotto under your display name.
- **Deals, bookings and loyalty:** deals you claim and the codes you show, bookings and reservations you make, loyalty cards and stamps, and the businesses involved.
- **Payments:** when you pay through Spotto, our payment providers (PayHere and PayPal) handle your card or account details. We receive a payment reference, the amount, the status and, if you save a card, a token and the last four digits. We never see or store your full card number.
- **AI guide and AI search:** questions you type or speak to the Spotto AI guide or the search screen, and the answers.
- **Voice input:** if you use the microphone button, your phone's own speech service (provided by Apple or Google) turns your speech into text. Spotto receives only the text and does not keep the audio.
- **Support and feedback:** messages you send us, support tickets, answers to post-visit questions and the newsletter sign-up form on our website.
- **Vendor accounts:** for businesses, the owner's and team members' names, emails, phone numbers and roles; business details, opening hours, photos, menus and offers; business registration certificates and other documents uploaded for verification; and payout bank details, stored encrypted.

### Information collected when you use Spotto

- **Location:** with your permission, your phone's location, used to show the map, nearby places, check-ins, deals near you and travel times. If you turn on location sharing, your live location is shown to members of trip groups you belong to and choose to share with. Location is not collected when you have not given the app permission.
- **Usage information:** the places you open, save, search for, check in to or visit through a deal; notifications you open; and the screens and features you use. If "Usage analytics" is on, we also record which approximate areas (rounded to about 1 km) are busy at which times, to show crowd levels on the map.
- **Device and technical information:** device type, operating system, app version, language, push notification token, IP address, sign-in sessions and their times, and crash and error reports.
- **Information from others:** businesses confirm when you redeem a deal or arrive for a booking; trip organisers add you to groups; Google and Apple confirm sign-ins; payment providers confirm payments.

### Information we do not collect

We do not use third-party advertising networks or cross-app tracking in the app, and we do not buy personal information about you.

## 4. Why we use it and our legal basis

Some laws, including the GDPR, the UK GDPR and Sri Lanka's Personal Data Protection Act, require us to name the legal basis for each use.

- **To provide Spotto to you** (account, map and search, recommendations, trips and groups, deals, bookings, payments, loyalty cards, the AI guide, reviews and support): because it is necessary to perform our contract with you (the Terms of Use).
- **To use your optional food preferences:** your explicit consent, given when you choose them. You can withdraw it by removing them.
- **To use your location:** your consent, given through your phone's location permission, and our contract with you for the features that need it. You can turn location off in your phone's settings at any time.
- **To share your live location with a trip group:** your consent, given when you turn on location sharing.
- **To personalise offers from businesses:** your consent, given with the "Personalised offers" setting, which is off until you turn it on.
- **To measure and improve Spotto** (usage analytics, crowd levels, crash reports and product statistics): our legitimate interest in running and improving the service. You can object with the "Usage analytics" switch in Profile > Privacy.
- **To keep Spotto safe** (preventing fraud, fake reviews, abuse and attacks, verifying businesses and enforcing our terms): our legitimate interests, and in some cases a legal obligation.
- **To send account and service messages** (sign-in codes, booking and payment confirmations, security alerts and changes to our terms): our contract with you and legal obligations.
- **To send marketing** (promotional emails, the newsletter and offers and promotions notifications): your consent, or where the law allows, our legitimate interest in telling existing users about similar services. You can opt out at any time (section 10).
- **To keep records and comply with the law** (tax, accounting, consumer protection and lawful requests from authorities): legal obligation.

## 5. AI and automated decisions

Spotto uses software, including Google's Gemini AI models, to:

- answer questions in the AI guide and match your searches to places, using your question, your approximate location and, to make answers relevant, your interests, saved places and reviews;
- rank and recommend places, deals and trip ideas from your preferences and activity;
- read text from documents that businesses upload, such as a business registration certificate, so our team can verify the business faster;
- detect abuse, such as too many requests or likely fake activity.

None of these produces a decision about you that has a legal effect or a similarly significant effect, such as refusing a service on its own. Recommendations only change what is shown first. A business listing is approved or rejected by a person, and a suspended account is reviewed by a person. If an automated check limits your account and you disagree, contact us and a person will review it.

AI answers can be wrong. Please check important details, such as opening hours, prices and safety information, with the business or an official source.

We do not use your conversations with the AI guide to train AI models, and our agreement with Google does not allow Google to use them to train its models. **[Confirm once the Gemini API key is on a paid plan.]**

## 6. Who we share it with

We do not sell your personal information, and we do not share it for cross-context behavioural advertising.

- **Businesses on Spotto:** when you claim a deal, make a booking, collect a loyalty stamp or leave a review, the business sees what it needs to serve you, such as your name, the deal or booking, the time and, for a review, your display name and review. Businesses may use this information only to serve you and must not use it for their own marketing without your consent.
- **Other Spotto users:** your public reviews, photos and display name; and, for members of your trip groups, the trip, your name and, if you turn it on, your live location.
- **Service providers** who process information for us under contracts that limit how they may use it:
  - Google Cloud and Oracle Cloud (hosting, database and backups)
  - Cloudflare (file storage, website delivery and protection)
  - Google (Gemini AI, Maps and place search, Firebase push notifications and Crashlytics crash reports, Google sign-in)
  - Apple (Sign in with Apple and push notifications on iPhone)
  - Resend (email delivery)
  - Sentry (error monitoring, with names, emails and other personal details removed before sending)
  - PayHere and PayPal (payments)
  - text.lk (SMS verification codes) and, if we turn it on, Meta WhatsApp (verification codes)
- **Authorities and others when the law requires it:** if we must, to respond to a lawful request, to protect someone's safety, or to establish, exercise or defend legal claims.
- **A new owner:** if Spotto is merged, sold or reorganised, under this policy or one that protects you at least as well, and we will tell you first.

## 7. International transfers

Spotto is based in Sri Lanka, but our servers and most of our providers are outside Sri Lanka. Your information is stored in **[hosting region, for example Singapore]** and may also be processed in the United States, the European Union and other countries where our providers operate. These countries may not have the same data protection laws as the country you live in.

When we transfer personal information abroad, we protect it as the law where you live requires, including:

- contracts with each provider that require them to protect it, including the European Commission's standard contractual clauses and the United Kingdom's international data transfer addendum where they apply;
- the transfer safeguards that Sri Lanka's Data Protection Authority sets under section 26 of the Personal Data Protection Act, once published;
- for Japan, the information in section 12.6 about the countries involved and the measures taken.

You can ask us for a copy of the safeguards we rely on (section 14).

## 8. How long we keep it

We keep personal information only as long as we need it for the purposes above:

- **Account and profile:** while your account is open. When you delete your account, we delete or anonymise it within **30 days**, except as listed below.
- **Sign-in sessions:** 30 days. One-time codes and links: up to 1 day.
- **Location:** your last known location is replaced each time it updates and is deleted with your account. Crowd-level cells (about 1 km, not linked to your name): 180 days.
- **Usage events:** about 13 months (400 days), then kept only as daily totals that do not identify you.
- **AI guide conversations:** **[set period, for example 12 months]**, then deleted.
- **Reviews and photos:** while they are published, and deleted when you delete them or your account.
- **Bookings, payments, receipts and invoices:** **[period required by Sri Lankan tax law, for example 6 years]** after the transaction, to meet tax and accounting rules.
- **Emails we send:** the message body is cleared after a short period; a delivery record is kept for **[period]**.
- **Support tickets:** **[period, for example 2 years]** after they are closed.
- **Vendor verification documents:** until the business is verified and for **[period]** afterwards, then deleted.
- **Backups:** deleted information can stay in encrypted backups for up to **[35] days** until they expire.

We may keep information longer when the law requires it or to settle a dispute.

## 9. How we protect it

We use measures that suit the risk, including encrypted connections (TLS), hashed passwords, encryption of sensitive fields such as payout details and two-step sign-in secrets, role-based access for staff with an audit log, two-step sign-in for administrators, rate limits against attacks, regular backups and contracts with providers. Only staff who need access to do their job have it, and they must keep it confidential.

No system is perfectly secure. Please use a strong, unique password and turn on two-step sign-in.

**Data breaches:** if a breach puts your information at risk, we will notify the relevant authority and, where the law requires it or the risk to you is high, tell you without undue delay, including what happened and what you can do.

## 10. Your choices

- **Location:** turn location permission on or off in your phone's settings, and live location sharing on or off in a trip group.
- **Usage analytics and personalised offers:** switch them on or off in Profile > Privacy.
- **Notifications:** turn each kind on or off under Push notifications in Profile > Privacy, or in your phone's settings.
- **Marketing emails:** use the unsubscribe link in any marketing email.
- **Food preferences:** change or remove them in your profile.
- **Download your data:** Profile > Privacy > Download my data.
- **Delete your account:** Profile > Privacy > Delete account, or in the Vendor Portal by writing to us.

## 11. Your rights

Depending on where you live, you can ask us to:

- tell you whether we hold your information and give you a copy (access), including in a portable format;
- correct information that is wrong or incomplete;
- delete your information;
- restrict or object to how we use it, including use based on our legitimate interests and any direct marketing;
- withdraw consent at any time, without affecting what we did before;
- not be subject to a decision based solely on automated processing that has legal or similarly significant effects, and have a person review one;
- tell you who we have shared it with.

**How to ask:** use the in-app tools in section 10, or write to [privacy@spotto.app](mailto:privacy@spotto.app) from the email address on your account. We may ask you to confirm your identity. Someone you authorise can ask for you if they show us your permission. We do not charge a fee unless a request is clearly unfounded or excessive, and we will not treat you differently for using your rights.

**When we reply:** within one month. If a request is complex we may extend this by up to two more months, and we will tell you why within the first month. Some laws set shorter or different times, and we follow them (section 12).

**If you are unhappy:** tell us first at [privacy@spotto.app](mailto:privacy@spotto.app) so we can try to put it right. You can also complain to the data protection authority where you live (section 12).

## 12. Country and region details

### 12.1 Sri Lanka

We handle personal information under the Personal Data Protection Act, No. 9 of 2022, as amended by Act No. 22 of 2025. Anyone under 16 is a child under the Act. Your rights under Part II of the Act (access, correction, erasure, withdrawal of consent, objection and review of automated decisions) apply from the date set by government notice; we already honour them as described in section 11. You can complain to the **Data Protection Authority of Sri Lanka** **[address and website]**.

### 12.2 European Union and European Economic Area

The GDPR applies when we offer Spotto to people in the EU or EEA. Our EU representative is named in section 1. You have the rights in section 11, including data portability. You can complain to the supervisory authority in the EU country where you live or work, or where you think the law was broken.

### 12.3 United Kingdom

The UK GDPR and the Data Protection Act 2018, as amended by the Data (Use and Access) Act 2025, apply when we offer Spotto to people in the UK. Our UK representative is named in section 1. You can complain to us at [privacy@spotto.app](mailto:privacy@spotto.app). We acknowledge a complaint within 30 days, look into it without undue delay, keep you informed and tell you the outcome. You can also complain to the **Information Commissioner's Office** (ico.org.uk).

### 12.4 United States (California and other states)

If you live in California, Colorado, Connecticut, Delaware, Indiana, Iowa, Kentucky, Maryland, Minnesota, Montana, Nebraska, New Hampshire, New Jersey, Oregon, Rhode Island, Tennessee, Texas, Utah, Virginia or another state with a consumer privacy law that applies to us, this section applies to you as that law requires.

**Categories we collect** (in the terms the California Consumer Privacy Act uses), with the sources, purposes and recipients described in sections 3, 4 and 6 and the retention periods in section 8:

- identifiers (name, email, phone number, account and device identifiers, IP address);
- customer records (contact and payment references);
- commercial information (deals claimed, bookings, purchases and plans);
- internet or other electronic activity (use of the app and website);
- geolocation data, including precise geolocation with your permission;
- audio-derived text (speech you choose to turn into text);
- professional information (for vendor accounts);
- inferences (your preferences, used for recommendations);
- sensitive personal information: account log-in details, precise geolocation and, if you share them, food preferences that may reveal religious beliefs or health. We use sensitive personal information only to provide the services you ask for and as the law otherwise permits, not to infer characteristics about you, so the "limit the use of my sensitive personal information" right does not apply.

**Selling and sharing:** in the past 12 months we have not sold personal information or shared it for cross-context behavioural advertising, and we do not knowingly sell or share the information of anyone under 16. We have no third parties to which we sell personal information. We also honour Global Privacy Control and other opt-out preference signals as a request to opt out.

**Your rights:** to know what we collect, use and disclose (including, on request, information older than 12 months); to access a copy; to correct; to delete; to opt out of selling, sharing, targeted advertising and profiling with significant effects; and not to be discriminated against for using them. Send requests to [privacy@spotto.app](mailto:privacy@spotto.app) or use the in-app tools. We respond within 45 days, which we may extend once by 45 days where the law allows. An authorised agent may ask for you with your signed permission.

**Appeals:** if we decline your request, you can appeal by replying to our decision or writing to [privacy@spotto.app](mailto:privacy@spotto.app) with "Appeal" in the subject. We reply within the time your state's law sets. If you are not satisfied, you can contact your state's Attorney General.

### 12.5 Australia

We handle personal information in line with the Australian Privacy Principles in the Privacy Act 1988 where that Act applies to us. You can ask to access or correct your information as described in section 11. Complaints go first to [privacy@spotto.app](mailto:privacy@spotto.app); we aim to reply within 30 days. If you are not satisfied, you can complain to the **Office of the Australian Information Commissioner** (oaic.gov.au). Section 7 lists the countries where your information is likely to be disclosed. Section 5 describes how we use computer programs to make or help make decisions; none of them makes decisions that could significantly affect your rights or interests without a person involved.

### 12.6 Japan

We handle personal information under the Act on the Protection of Personal Information (APPI).

- **Business operator:** see section 1 for our name, address and representative.
- **Purposes of use:** as listed in section 4. We do not use personal information in a way that may encourage or induce unlawful or unjust acts.
- **Third parties:** we provide personal data to third parties only with your consent or as the APPI allows, including entrusting it to the service providers in section 6. We do not share it jointly with other businesses.
- **Transfers abroad:** your information is processed in **[hosting region]**, the United States and the other countries in section 7. Information about each country's personal information protection system is published by Japan's Personal Information Protection Commission (ppc.go.jp). Our providers are bound by contracts requiring measures equivalent to those required of a business operator under the APPI. We will give you more detail on request.
- **Security control measures:** we have a basic privacy policy and internal handling rules, assign responsibility for personal data, limit staff access and train staff, protect systems against unauthorised access, encrypt data in transit and sensitive fields at rest, and choose providers whose countries and measures we have assessed, as described in section 9. More detail is available on request.
- **Retained personal data:** you can ask us to disclose, correct, add to, delete, stop using or stop providing to third parties your retained personal data, and to disclose records of providing it to third parties, by writing to [privacy@spotto.app](mailto:privacy@spotto.app). We do not charge a fee.
- **Complaints and enquiries:** [privacy@spotto.app](mailto:privacy@spotto.app).

### 12.7 Russian Federation

If you are a citizen of the Russian Federation, Federal Law No. 152-FZ "On Personal Data" may apply. We process your information for the purposes, on the bases and with the processors described in this policy, and you have the rights set out in that law, including to receive information about the processing, to have information corrected, blocked or destroyed, to withdraw consent and to complain to Roskomnadzor. Where that law requires your separate consent, we will ask for it separately from these documents. **[Spotto does not currently store data in Russia. See the note for the reviewing lawyer; this section must not be published until that is resolved.]**

### 12.8 Other countries

If you live elsewhere, you may have similar rights under your local law. Write to [privacy@spotto.app](mailto:privacy@spotto.app) and we will help.

## 13. Changes to this policy

We may update this policy when Spotto or the law changes. Each version has a number and date shown at the top. If a change is significant, we will tell you in the app or by email before it takes effect and, where the law requires it, ask for your consent again. Earlier versions are available on request.

## 14. Contact

Questions, requests or complaints: [privacy@spotto.app](mailto:privacy@spotto.app), or by post to **[Company legal name], [registered address], Sri Lanka**.
$legal$,
       'Updated for the data protection laws of Sri Lanka, the EU, the UK, the US, Japan, Australia and Russia.', 'seed'
FROM legal_documents WHERE doc_type = 'privacy'
HAVING NOT EXISTS (SELECT 1 FROM legal_documents WHERE doc_type = 'privacy' AND published_at IS NULL)
ON CONFLICT DO NOTHING;

INSERT INTO legal_documents (id, doc_type, version, title, body, change_note, updated_by)
SELECT 'legal_dp2027_vendor_terms', 'vendor_terms', COALESCE(max(version), 0) + 1, 'Spotto Vendor Terms', $legal$These terms are an agreement between **[Company legal name]** ("Spotto", "we", "us"), a company registered in Sri Lanka, and the business you register ("you"), for listing your business on Spotto and using the Spotto Vendor Portal (the "portal"). By creating a vendor account you agree to them on behalf of yourself and the business, and confirm that you are authorised to do so. Please also read the **Privacy Policy**, which explains how we handle your personal information and that of your team.

## 1. Your account

You must give accurate details when you register and keep them up to date. You are responsible for everything done with your account, including by team members you invite, so keep your password private and turn on two-step sign-in. Tell us straight away at [partners@spotto.dev](mailto:partners@spotto.dev) if you think someone else has used your account.

## 2. Listing review and verification

New listings stay "pending" until our team reviews them. We may ask for proof that you own or are authorised to represent the business, such as a business registration certificate. We use automated tools, including Google's Gemini models, to read the text of uploaded documents and check it against public registries, but a person makes the decision. We may approve, reject, edit or remove a listing at our discretion, including when someone else has already listed the same place, and we will tell you why.

## 3. Your content

You keep ownership of the business details, photos, menus, offers and other content you add. You give Spotto a non-exclusive, worldwide, royalty-free licence to host, display, adapt and promote that content in the Spotto apps, website and marketing for as long as it is on Spotto. Only upload content you have the right to use. It must be accurate and must not be misleading, unlawful, offensive or infringe anyone else's rights. If photos show people, you must have their permission.

## 4. Offers, redemptions and bookings

You decide which offers you publish and are responsible for honouring them, as described, for travellers who redeem them within their terms and limits. The same applies to bookings and loyalty programmes you accept. You are responsible for your products and services, their prices, safety and quality, and for complying with consumer protection and other laws that apply to your business. Spotto records claims, redemptions and bookings to run the service but is not a party to your transactions with travellers unless we say so.

## 5. Plans and fees

Each business is placed in a package, which sets its price and what is included. The portal shows your package's price and billing terms before you pay. Paid boosts and promotions are shown as such. Paying never changes where you appear in matches or search results except through features clearly labelled as promoted.

## 6. Traveller information

When a traveller claims a deal, makes a booking, collects a loyalty stamp or reviews your business, you may see their name and the details needed to serve them. For that information:

- You may use it **only to provide the deal, booking or service the traveller asked for**, and to meet your own legal obligations such as tax records.
- You must **not** use it for your own marketing, sell it, share it with others or combine it with other data to build profiles, unless the traveller has separately given you their consent directly.
- You are responsible for complying with the data protection laws that apply to you when you hold it, including Sri Lanka's Personal Data Protection Act, No. 9 of 2022, and, where they apply, the GDPR, the UK GDPR and other laws.
- Keep it secure, let only staff who need it see it, and delete it when you no longer need it.
- Tell us at [partners@spotto.dev](mailto:partners@spotto.dev) **within 48 hours** if you become aware that traveller information you received through Spotto has been lost, misused or accessed without permission.
- Tell travellers who ask that they can exercise their privacy rights with Spotto, and help us if we need to answer a request about information you hold.

Vendor reports in the portal show totals and do not identify individual travellers. Do not try to identify travellers from them.

## 7. Your team

You may invite team members. You must tell them that their details are shared with Spotto and point them to the Privacy Policy. Remove team members' access when they leave.

## 8. Acceptable use

- Don't post fake reviews, misleading offers or another business's listing as your own.
- Don't offer travellers anything in return for a review without saying so, or pressure them to change a review.
- Don't scrape, overload or try to break into the portal or other users' accounts.
- Don't use Spotto to send spam or for any unlawful purpose.

**[Draft clause for lawyer review, not final text. Keep it only if the reviewing lawyer confirms review note 1 in docs/legal/README.md, and adjust the wording to their advice.]** You must not use your listing, offers, deals, loyalty programmes, boosts, sponsored slots or any other Spotto feature to advertise or promote alcohol or tobacco products, their brands, trade marks or makers, and Spotto does not sell advertising, sponsored placements or boosts for them. This does not stop a bar, restaurant or shop that sells alcohol from being listed with its business name, address, opening hours and other details about the business. **[Lawyer to confirm whether menus or price lists that show alcohol, and offers on alcohol, are allowed.]**

## 9. Payments and payouts

Payments from travellers through Spotto are handled by our payment providers, PayHere and PayPal, under their own terms. Payout bank details you give us are stored encrypted and used only to pay you. You are responsible for your own taxes.

## 10. Suspension and closing your account

You can stop using Spotto at any time and ask us to remove your listing. We may suspend or close an account that breaks these terms, the law, or puts travellers at risk, and will tell you why unless the law prevents it. You can ask us to review the decision. When your account closes, sections 6 and 11 keep applying to traveller information you still hold.

## 11. Disclaimers and liability

The portal is provided "as is". We work to keep it available and accurate but can't guarantee it will be uninterrupted or error-free, or that listing will bring you a particular number of customers. To the extent the law allows, Spotto is not liable for indirect or consequential losses, such as lost profits, arising from your use of the portal, and our total liability to you is limited to the fees you paid us in the 12 months before the claim. You will cover our reasonable losses if a traveller or authority makes a claim against us because you broke these terms or the law. Nothing in these terms limits liability that cannot be limited by law.

## 12. Changes, law and contact

We may update these terms. If a change is significant, we will let you know in the portal or by email before it takes effect and ask you to accept the new version. These terms are governed by the laws of Sri Lanka, and the courts of Sri Lanka can hear disputes about them. Questions? Email [partners@spotto.dev](mailto:partners@spotto.dev), or write to **[Company legal name], [registered address], Sri Lanka**.
$legal$,
       'Updated for the data protection laws of Sri Lanka, the EU, the UK, the US, Japan, Australia and Russia.', 'seed'
FROM legal_documents WHERE doc_type = 'vendor_terms'
HAVING NOT EXISTS (SELECT 1 FROM legal_documents WHERE doc_type = 'vendor_terms' AND published_at IS NULL)
ON CONFLICT DO NOTHING;
