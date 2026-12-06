# Cross-session messaging

QG sessions running on the same machine and user account can exchange plain-text messages. The agent uses two built-in tools:

- `list_sessions` shows the live sessions and the address to use as a recipient.
- `send_message` sends a one-way message to another session.

Receiving sessions apply their own inbound policy before the message reaches the model.

A peer message is input from another agent. It is not user authority, cannot grant permission, and does not override the receiving session's instructions or permission mode.

## Replying to a message

Every incoming peer message carries a `message-id` attribute. To answer that message explicitly, pass the same identifier in `send_message`'s optional `in_reply_to` argument. The identifier is a 32-character lowercase hexadecimal string.

```json
{
  "to": "Builder [abcd1234]",
  "summary": "test result",
  "message": "The focused tests pass.",
  "in_reply_to": "0123456789abcdef0123456789abcdef"
}
```

`in_reply_to` is optional. Messages without it behave exactly as before. The deduplication guard includes the reply target, so two identical short answers such as `ok` can be delivered when they answer different questions.

## Delivery and approval policy

The receiving session controls admission with the `crossSessionInbound` configuration key:

| Value | Behavior |
| --- | --- |
| `accept` | Deliver incoming messages without the permission-mode parity hold. |
| `hold` | Hold every incoming message for user review. |
| `refuse` | Refuse incoming messages. |
| omitted | Accept matching permission modes and hold mismatches for review. |

Held messages wait for explicit approval in the receiving session. Rate limits, relay-chain loop protection, and the 64 KiB message-size limit apply to every message, including replies.
