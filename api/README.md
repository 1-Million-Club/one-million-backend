# API contract

| File | For | Generates |
|---|---|---|
| `app.yaml` | The mobile app (`/api/v1`) | Go: `internal/api/appapi`. Dart: `make api-dart` |
| `admin.yaml` | The review web (`/admin/v1`) | Go: `internal/api/adminapi` |

There are two specs so the app's Dart client never carries admin routes. Only Jesse edits them.

## Changing the contract

1. Edit the spec.
2. `make api-lint`
3. `make api-gen`, then make the server compile against the new interface.
4. Commit the spec and the generated code together. `make api-check` fails if they've drifted.

Adding a field or an endpoint is fine. Renaming or removing one breaks the app, so add the new thing, move the app over, then remove the old one in a later release.

## Choices worth knowing

- Money is `{ amountMinor, currency }` in pesewas. Percentages are basis points (3512 = 35.12%). Months are `YYYY-MM`.
- One error body, `ApiError`, with a stable `code`. Not `Error`, which clashes with Dart's built-in class.
- Actions are nouns: `POST /contributions/{id}/withdrawals`, `/approvals`, `/rejections`.
- After a correct code, a first-time member gets a 15-minute claim token. Only `/claim` routes accept it, and confirming swaps it for a normal session.
- The Dart client uses `dart-dio` with the default `built_value` serializer. The `json_serializable` option failed to build when we tried it in December 2026.
- Not in the specs yet: push devices, the inbox, Learn, and admin member edits. They're added with their areas.
