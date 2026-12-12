### Part 68b-2: a guest's password or codes

Built in forge 68b-2 (`documentation/MultiTenant.md` › *Changed in forge 68b-1 and 68b-2*): after a guest's second sign-in by code the guest client is told to ask once how they want to sign in (`askMethod`); `POST /api/v1/guest/method` and `/login`; `User.SignInMethod`, `CodeSignIns`, `AskMethodAfter`. Codes always remain a way in. The guest client (68g) draws the question and the password form.
