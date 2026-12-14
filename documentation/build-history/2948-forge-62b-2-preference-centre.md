## Forge 62b-2: sign-ups and the preference centre

Topics name the forms that subscribe (with an optional consent box and double opt-in by a confirmation email); contacts change their topics, confirm or unsubscribe at `/prefs/<token>`, a signed link for one contact, without signing in ([GTM.md](../GTM.md) › *Built in forge 62b-2*). A later sender (62c, 62d) puts *Preferences link* in every email's footer and its `/unsubscribe` address in `List-Unsubscribe`, and every fixture seeding Forge's starter registers `gtmprefs.Contribute`.
