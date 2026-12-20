# T140 basic and WebRTC session plan

Build on the existing `t140` package so an application can create a concrete
basic RTP session or a concrete WebRTC data-channel session, exchange SDP
through its own signaling, and read and write T.140 text. Follow the existing
`media` package's session lifecycle and configuration style. Separate structs
and focused duplication are preferable to a new transport framework.

This is a scouting and pair-programming plan. Step 1 now has a concrete
contract draft below, awaiting its review checkpoint. No production changes
have been made by this work; Steps 2-11 remain open.

## Scope and working baseline

- Repository: `github.com/emiago/diago`, local branch **`rtpt140`**. This is the
  branch found for the requested `rtp140` work.
- Inspected revision: `00660e32104889df927f7cf6fa75ca1fe588018a`.
- Scouted on 2026-11-29. Recheck the working tree before starting a step.
- Keep implementation in `t140/`, with tests beside the corresponding files.
- SDP generation and consumption belong to the media session. Sending SDP in
  SIP, WebSIP, HTTP, or another signaling protocol belongs to the caller.
- SIP/WebSIP integration, INVITE/UPDATE/re-INVITE routing, registration,
  authentication, and audio handoff are outside this implementation.
- Text delivery is independent of display or TTS playout. This package does
  not schedule the user's presentation or implement an LLM client.
- Turn IDs, punctuation-based segmentation, VAD, completion events, and
  interruption messages remain application concerns. Do not invent T.140
  control codes or treat a transport message as a conversational turn.

The first milestone is a usable text-only session for each transport, retaining
the existing basic session's documented direct-RTP limitations. A second
milestone addresses the missing RTP reliability mechanisms before making a
broader standard-SIP text interoperability claim.

## What exists and what is missing

| Area | Finding | Consequence |
| --- | --- | --- |
| Basic text session | [`t140/session.go`](t140/session.go) exposes `Session`, `Config`, constructors, and standalone text SDP. It embeds `media.MediaSession`. | Extend this path rather than replace it. Decide compatibility before changing public method signatures. |
| Text packet I/O | [`t140/rtp_packet_writer.go`](t140/rtp_packet_writer.go) validates UTF-8, adds initial synchronization, and writes one block per RTP packet. [`t140/rtp_packet_reader.go`](t140/rtp_packet_reader.go) removes initial synchronization and supports small caller read buffers. | Reuse the text rules, but keep RTP headers and packet limits out of data-channel I/O. Current maximum payload is 1488 bytes, reduced by the initial synchronization bytes. |
| Existing limitations | [`t140/RFC_COMPLIANCE.md`](t140/RFC_COMPLIANCE.md) already documents absent RED, ordering/loss handling, pacing, `cps`, and RTCP participation. | Passing the current loopback tests does not establish reliable Internet RTP text. Use this review as the baseline, not as a separate feature backlog to implement blindly. |
| Audio WebRTC | [`media/media_session_webrtc.go`](media/media_session_webrtc.go) directly implements ICE and DTLS-SRTP, with `Init`, SDP exchange, `Finalize`, `Rollback`, `Fork`, and `Close`. | Copy its applicable lifecycle and configuration patterns into a separate text type. Its audio SDP and SRTP finalization cannot be reused unchanged. |
| DTLS configuration | [`media/dtls.go`](media/dtls.go) sets `StopReaderAfterHandshake: true` and supplies SRTP profiles by default. Audio finalization requires an SRTP profile and exports its keys. | A text-only data channel needs DTLS application-data reads to continue and does not require SRTP key export. This is an early compatibility check. |
| Available dependencies | `pion/sctp v1.9.5` and `pion/datachannel v1.6.0` are already indirect dependencies. Pion `webrtc/v3` is used by the existing peer integration tests, not the production audio session. | Try the direct ICE/DTLS/SCTP route first. Verify the pinned APIs before promoting dependencies to direct use; no upgrade is assumed. |
| Negotiated channels | The pinned data-channel library has `Config.Negotiated`, stream I/O, and buffered-amount controls. Its SCTP association accepts a `net.Conn` and closes that connection itself. | Verify externally negotiated channel behavior and define the close-ownership chain explicitly. |
| SDP parsing | [`media/sdp/sdp.go`](media/sdp/sdp.go) flattens attribute scope and rejects more than one media line. Audio WebRTC already uses `pion/sdp/v3`. | Use scoped parsing for new text negotiation, without rewriting the legacy audio SDP parser. |

Existing checks run during scouting:

```sh
go test ./t140
go test ./media -run '^TestMediaSessionWebrtc(ICEAndSRTP|PionBrowserPeer)$' -count=1 -timeout=45s
```

Both passed. The Pion peer test is a native protocol interoperability test,
not a test run in an actual browser. No broader test result is implied.

## Proposed shape

Keep `t140.Session` and `t140.Config` for basic RTP. Add concrete
`t140.SessionWebrtc` and `t140.SessionWebrtcConfig` types, following the spelling
and usage style of `media.MediaSessionWebrtc`. These names are proposals to
settle in Step 1.

Basic construction should remain straightforward through the existing
constructors. WebRTC construction should have a documented usable default
configuration plus explicit certificate and network settings where required.
It should follow the familiar gather, offer/answer, finalize, exchange, close
lifecycle. An application should not have to configure SCTP internals to send
ordinary text.

The two concrete types need equivalent text-I/O behavior, not forced identity
of every transport-specific method. Existing `Session.LocalSDP()` and
`Session.RemoteSDP([]byte)` differ from the audio WebRTC signatures; Go cannot
overload them. Preserve compatibility or make any migration explicit.

Share only small text helpers with demonstrated use in both paths. Copy
relevant ICE/configuration/fingerprint helpers if that is simpler than changing
`media`. Do not embed the audio WebRTC session or introduce a generic session
interface, marker methods, implementation detection, or a media-package
refactor just to remove duplication.

Ownership must be explicit: a session owns its transport lifecycle; text
reader/writer wrappers borrow the session. Define whether a supplied basic
`MediaSession` transfers ownership on successful construction, including who
closes it after an error. For WebRTC, account for SCTP closing its DTLS
connection and the ICE agent owning the network resources. Snapshot related
state together, release locks before closing or invoking callbacks, and avoid
holding owner locks across blocking I/O.

Separate text and audio structs will initially have separate transport owners.
They do **not** automatically provide a shared audio/text PeerConnection or
BUNDLE transport. Preserve stable SDP media identifiers and clear lifecycle
hooks for later integration, but do not promise same-transport audio upgrade
until that media coordination is designed.

## Steps for pair programming

Work through one numbered step at a time. Review the public behavior, diff,
and relevant test result together before moving on. A larger step can be split
at its stated checkpoint; keep subsequent steps unimplemented until needed.

### Step 1 Agree on session defaults and the public contract

- [x] Write down the concrete basic and WebRTC types, constructors/default
  configuration, text reader/writer access, and offer/answer lifecycle.
- [ ] Review the contract draft below before starting Step 2.
- Decide whether callers submit complete text blocks or arbitrary byte-stream
  fragments. Recommend complete valid UTF-8 blocks for writes, matching the
  existing low-level writer; byte-stream reads may split characters across
  calls and must be documented accordingly.
- Define readiness, one reader, serialized writers, cancellation, EOF/error
  behavior, and ownership of injected transports. Clarify buffer ownership
  when text is queued or retained.
- Keep raw T.140 controls available to the application; rendering is outside
  the package. Define initial synchronization consistently across transports.
- Record the initial RTP support boundary and how callers choose the two
  session types. Select defaults for receive capacity, chunk size, queue
  bounds, and timing; distinguish recommended initial values from RFC rules.

**Checkpoint:** two short usage sketches show SDP exchanged by a caller-owned
signaling mechanism and text exchanged without audio-track setup. Compatibility
with existing `t140` callers is explicit. No signaling methods are added.

#### Step 1 contract draft (2026-11-29)

This is the target contract for later steps, not documentation of APIs already
implemented. The current constructors and packet reader/writer continue to
work. Review this draft before treating its new names and defaults as agreed.

**Types and construction.** Keep `Session`, `Config`, `NewSession`,
`NewSessionWithConfig`, and `NewSessionWithMedia`, including their current
signatures. Add `SessionWebrtc` and `SessionWebrtcConfig`. Use
`NewSessionWebrtc(ctx context.Context, conf SessionWebrtcConfig)
(*SessionWebrtc, error)` as a convenience constructor that calls
`Init(ctx, conf)`. Also support a zero-value `SessionWebrtc` followed by
`Init(ctx, conf, onICEStateChange ...func(ice.ConnectionState)) error`, matching
the audio session's optional callback pattern. Initializing twice is an error.

`SessionWebrtcConfig{}` is usable: generate a session-local self-signed ECDSA
P-256 certificate when none is supplied; gather UDP IPv4/IPv6 host candidates;
do not contact public STUN/TURN servers by default. Expose `DTLS
media.DTLSConfig` for supplied certificates and the applicable audio-style
`ICEURLs`, `IPFamilies`, `CandidateTypes`, `PortMin`, `PortMax`, `Timeouts`,
`IncludeLoopback`, `InterfaceFilter`, `IPFilter`, and `RemoteIPFilter` settings.
Reuse the existing media configuration value types where appropriate, without
embedding its audio session. SRTP-specific settings do not enable secure RTP
on this text session; its DTLS adapter must continue application-data reads
and verify the SDP certificate fingerprint.

**Text access.** Add `Read([]byte) (int, error)`, `Write([]byte) (int, error)`,
`WriteString(string) (int, error)`, `ReadContext(context.Context, []byte)
(int, error)`, and `WriteContext(context.Context, []byte) (int, error)` to both
concrete session types. The non-context methods use the session lifetime.
Each session owns one text decoder and one serialized text writer. Existing
`NewRTPPacketReaderSession` and `NewRTPPacketWriterSession` remain available as
low-level, one-packet adapters; their existing oversized-write error and
signatures remain unchanged. Applications choose either session-level I/O or
the packet adapters for a session, because mixing them consumes the same
transport and can duplicate synchronization state.

Every non-empty write supplies complete valid UTF-8 and complete T.140 code
elements. Arbitrary fragments of an encoded character or a control sequence
across calls are unsupported. Validate the entire input before sending any
part; invalid UTF-8 returns `(0, ErrInvalidUTF8)`. Session-level writes can be
larger than a packet/message and are split in Step 7. Read is a byte stream:
small buffers may divide UTF-8 characters, and transport or write boundaries
are not application events. Applications decoding characters must retain
partial characters between reads. Empty writes/reads return `(0, nil)`.

Splitting must preserve complete UTF-8 characters and multi-character T.140
code elements, including CRLF. Step 3 must enumerate and test the supported
control sequences against T.140 before implementing the splitter. Keep a base
character with following combining marks when it fits; reject an indivisible
element/composite larger than the effective transport limit using a distinct
size error rather than corrupting it. This is a conservative implementation
policy for [RFC 4103 Section 3.3](https://www.rfc-editor.org/rfc/rfc4103.html#section-3.3).
Do not normalize Unicode or interpret presentation controls. A caller must
keep a composite sequence within one write if it wants that grouping retained.

Both transports prepend one U+FEFF at the start of their outgoing text stream
and consume one leading U+FEFF on receive. Later U+FEFF and all other controls
are returned unchanged. Missing initial synchronization is accepted for
compatibility. Empty transport blocks do not consume initial state, and
synchronization-only input must not make a non-empty high-level read return
`(0, nil)`. A new session starts fresh synchronization state; there is no replay.

**Lifecycle and readiness.** Preserve basic `LocalSDP() []byte` and
`RemoteSDP([]byte) error`. Basic session-level I/O becomes ready after consuming
a valid remote description and generating the corresponding local description.
No separate basic `Finalize` call is required. Legacy packet adapters retain
their existing ability to use an explicitly configured RTP destination.

The WebRTC lifecycle is `Init`, `LocalSDP(ctx, answered) ([]byte, error)`,
`RemoteSDP(ctx, body, offered) error`, then `Finalize(ctx) error`. For parity
with audio, `answered=false` generates an offer and `offered=false` consumes
an offer. The answerer generates its answer with `answered=true`; the offerer
consumes it with `offered=true`. Remote SDP validation returns without waiting
for the peer to receive the answer or finish ICE. `Finalize` waits for ICE,
DTLS, SCTP, and the negotiated text channel. Contexts passed to `Init` and SDP
methods bound those calls, not the established session lifetime.

Before readiness, non-empty high-level I/O returns `ErrNotReady` without
retaining data. Direction-disabled operations return `ErrSendingDisabled` or
new `ErrReceivingDisabled`. An inactive negotiated session may be transport
ready while both text directions are disabled. Readiness is checked by I/O;
there is no separate polling API in the initial contract. Failed negotiation
does not overwrite a working description. Repeated local SDP reads preserve
origin identity, version, media ID, and channel ID until a committed change.

Initial WebRTC negotiation accepts one externally negotiated, reliable,
ordered `t140` channel using `dcmap`/`dcsa`; there is no DCEP fallback. Use
`mid:text` for a generated standalone description, retaining the selected
remote MID when answering. Channel direction is scoped to `dcsa`, following
[RFC 8865 Section 4](https://www.rfc-editor.org/rfc/rfc8865.html#section-4).
Stream-ID selection and DTLS-role validation are settled against RFC 8864 in
Step 5; do not expose a mandatory SCTP configuration knob. Changed ICE
generations, channel identities, and transport parameters require a replacement
session. Initially accept an identical description again, but reject other
updates explicitly. `Fork(ctx)` creates an initialized independent transport
with copied configuration, and `Rollback()` discards staged descriptions
without closing the active transport. Neither implements signaling or replay.

**Concurrency, cancellation, and errors.** Support one active reader and
concurrent writers serialized across complete calls, with one read and one
write allowed simultaneously. Concurrent read calls are unsupported. Serialize
negotiation calls externally; `Close` may run concurrently with any operation.
Do not mutate exported configuration or injected transports after construction.

Context-aware operations must unblock on cancellation, including waiting for
writer ownership, pacing, queue space, and transport progress. Reads cancelled
before delivering bytes return the context error without consuming pending
text. Cancelling a write returns its accepted prefix count and the context
error; an already accepted prefix cannot be withdrawn. If aborting an active
library write requires closing the association, fail and close the session
explicitly rather than leave a blocked goroutine. Test that case in Steps 6-7.
Cancelling `Init` or `Finalize` cleans up partial resources and requires a new
session. Cancellation while waiting for writer ownership does not close it.

`Write` succeeds after all reported bytes have been handed to the transport,
including any batching delay; success is not a peer acknowledgement or display
confirmation. On partial failure, `n` counts caller bytes handed off, excluding
synchronization. Do not automatically replay failed writes. Validate before
transmission where possible, and document ambiguous delivery on transport
failure. Caller buffers are borrowed only during the call. Any retained data
is copied into bounded session-owned storage; callers may reuse buffers after
return. Never retain an entire large caller write merely to chunk it later.

`Close` is idempotent, cancels work, releases resources, and unblocks I/O; it
does not flush pending text. Buffered received text drains before clean remote
EOF, while explicit local close discards pending work. High-level local-close
operations return `net.ErrClosed`. WebRTC clean peer closure ends reads with
`io.EOF`; other transport failures remain distinguishable errors. UDP has no
peer-close notification, so silence is not EOF. Preserve the existing packet
reader's mapping of local socket close to EOF for compatibility.

**Ownership.** Successful `NewSessionWithMedia` transfers exclusive ownership
of the supplied media session to the text session, including both sockets.
Construction failure leaves it owned by the caller and must not mutate it.
The allocating constructors close their own media session on failure. Reader
and writer adapters borrow their session and never close its transport.

For WebRTC, the session owns the ICE agent and the transport stack. After SCTP
takes ownership of the DTLS connection, session cleanup closes the association
and lets it close DTLS; before that handoff, cleanup closes DTLS directly.
The ICE agent owns network resources. Step 2 must verify this chain and the
DTLS/ICE close interaction with the pinned libraries. Snapshot all owned state
under one owner lock, detach it, then close outside that lock. Callbacks and
blocking I/O also run outside the owner lock.

**Selected defaults for later implementation.** These apply to new high-level
I/O as the corresponding steps land; they do not change today's packet API.

| Setting | Basic RTP | WebRTC data channel | Basis |
| --- | --- | --- | --- |
| Direction | `sendrecv` | `sendrecv` | Existing basic default; initial bidirectional text |
| Local receive capacity (`ReceiveCPS`) | 30 characters/s | 30 characters/s | Protocol fallback; independently advertised per direction |
| Target chunk (`ChunkSize`) | 1024 bytes | 1024 bytes | Implementation choice, including synchronization bytes |
| Hard wire-message receive limit (`MaxMessageSize`) | Existing 1488-byte RTP payload budget | 16 KiB advertised SCTP user message | Implementation bounds, not RFC-mandated sizes |
| Decoded receive backlog (`ReceiveBufferSize`) | 64 KiB | 64 KiB | Implementation choice, excluding separate protocol buffers |
| Outbound buffered payload (`SendBufferSize`) | 64 KiB | 64 KiB | Aggregate bounded staging/transport budget to prove in Step 7 |
| Active batching (`BufferInterval`) | 300 ms | 300 ms | Recommended starting interval; first post-idle text is prompt |
| ICE liveness | N/A | 5 s disconnected, 25 s failed, 2 s keepalive | Existing media defaults |

Add the common text settings as direct fields on both configuration structs,
with zero selecting defaults; `MaxMessageSize` is WebRTC-only. Validate
inconsistent bounds. `ReceiveCPS` is a positive integer when set. Capacity
and byte limits are independent. Use the peer's receive capacity to pace
sending; the fallback and ten-second accounting come from
[RFC 4103 Section 6](https://www.rfc-editor.org/rfc/rfc4103.html#section-6).
Count Unicode scalar values rather than UTF-8 bytes, conservatively including
controls. Step 7 must demonstrate the chosen accounting with boundary tests.
Keep batching latency separate from the time needed to honor a low peer rate.
`Write` sends its final buffered chunk before returning, so the initial API
does not require a separate `Flush` method.

The effective WebRTC send-message limit is the smaller of the implementation
limit and the peer's limit. A peer's omitted value means 65536 bytes; zero
does not disable our local bounds, per
[RFC 8841 Section 6.1](https://www.rfc-editor.org/rfc/rfc8841.html#section-6.1).
For RTP, subtract synchronization and any future RED overhead from its packet
budget. Queue saturation blocks instead of allocating unbounded memory. A
WebRTC receiver stops draining into its application queue to propagate SCTP
backpressure; a basic UDP receiver cannot do that reliably and must report
overflow rather than silently drop text. Explicitly bound SCTP buffers as well
as the application queue in Step 7. Byte caps do not include kernel buffers or
protocol metadata; no total-process-memory claim follows from them.

**Delivery boundary.** Target Milestone A first, then continue the separately
reviewed RTP reliability work through Milestone B. Basic RTP remains a trusted,
lossless direct `RTP/AVP` path until those later checks pass. No RED, ordering,
RTCP, secure RTP, shared audio transport, or BUNDLE support is implied by the
new API. High receive capacity on WebRTC can be configured for generated text;
it does not remove RFC 4103's automated-bulk-output restriction on the RTP side.

**Usage sketches (target API, not yet executable examples).** Both sketches
show caller-owned in-memory SDP exchange; replacing assignment with signaling
belongs to the application. Error handling is explicit, and no audio exists.

```go
// Basic RTP: inside a function returning error; ctx comes from the caller.
a, err := t140.NewSession(net.IPv4(127, 0, 0, 1), 0)
if err != nil { return err }
defer a.Close()
b, err := t140.NewSession(net.IPv4(127, 0, 0, 1), 0)
if err != nil { return err }
defer b.Close()

offer := a.LocalSDP() // Caller delivers offer to B.
if err := b.RemoteSDP(offer); err != nil { return err }
answer := b.LocalSDP() // Caller delivers answer to A.
if err := a.RemoteSDP(answer); err != nil { return err }

if _, err := a.WriteContext(ctx, []byte("Hello 👋")); err != nil { return err }
buf := make([]byte, 256)
n, err := b.ReadContext(ctx, buf) // A stream fragment, not necessarily a full write.
if err != nil { return err }
consumeTextBytes(buf[:n]) // Application-owned rendering/decoding.
```

```go
// WebRTC: ctx must have a deadline for gathering and finalization.
conf := t140.SessionWebrtcConfig{IncludeLoopback: true}
a, err := t140.NewSessionWebrtc(ctx, conf)
if err != nil { return err }
defer a.Close()
b, err := t140.NewSessionWebrtc(ctx, conf)
if err != nil { return err }
defer b.Close()

offer, err := a.LocalSDP(ctx, false) // Caller delivers offer to B.
if err != nil { return err }
if err := b.RemoteSDP(ctx, offer, false); err != nil { return err }
answer, err := b.LocalSDP(ctx, true) // Caller delivers answer to A.
if err != nil { return err }
if err := a.RemoteSDP(ctx, answer, true); err != nil { return err }

// Both endpoints must finalize concurrently after the answer is delivered.
group, connectCtx := errgroup.WithContext(ctx)
group.Go(func() error { return a.Finalize(connectCtx) })
group.Go(func() error { return b.Finalize(connectCtx) })
if err := group.Wait(); err != nil { return err }

if _, err := a.WriteContext(ctx, []byte("Hello 世界")); err != nil { return err }
buf := make([]byte, 256)
n, err := b.ReadContext(ctx, buf)
if err != nil { return err }
consumeTextBytes(buf[:n])
```

Step 1 baseline: branch `rtpt140`, revision `00660e3`; `go test ./t140` passed.
The unrelated untracked audio-silence files present on entry were left intact.

### Step 2 Prove the direct WebRTC transport combination

- [ ] Use a small focused test to establish the existing forked DTLS
  connection as a carrier for the pinned SCTP/data-channel libraries.
- Start with the relevant direct ICE/DTLS patterns from `media/`, without
  audio codec requirements or SRTP finalization. Keep certificate fingerprint
  verification; enable DTLS reads after the handshake.
- Establish a reliable, ordered, externally negotiated channel and exchange
  one UTF-8 block each way. Verify the negotiated path does not depend on a
  DCEP OPEN/ACK exchange.
- Exercise cancellation during SCTP establishment and cleanup after partial
  initialization. Confirm the actual close chain in the pinned libraries.

**Likely area:** focused `t140` transport tests and small private helpers.
**Checkpoint:** one bidirectional text round trip over real DTLS application
data, with deterministic timeout and cleanup. A successful DTLS handshake
alone is insufficient. If this combination fails, diagnose it before choosing
a dependency change or introducing a production PeerConnection wrapper.

### Step 3 Extract the shared text rules

- [ ] Isolate UTF-8 validation, initial synchronization handling, and safe
  splitting from RTP-specific framing where both transports need them.
- Preserve current RTP reader/writer behavior and payload-type remapping.
- Make large-write splitting respect complete UTF-8 characters and T.140 code
  elements. Decide and document handling of composite sequences rather than
  silently cutting multi-byte characters or control sequences.
- Keep receive buffers bounded and preserve unread data when an application's
  buffer is smaller than the incoming block.

**Likely files:** `t140/rtp_packet_reader.go`, `t140/rtp_packet_writer.go`, and
focused `t140` text helper/I/O files.
**Checkpoint:** existing RTP tests still pass; new cases cover invalid UTF-8,
small reads, multibyte boundaries, synchronization-only input, and controls.

### Step 4 Make basic-session SDP usable independently of signaling

- [ ] Extend the basic path to select its text media section using scoped SDP
  parsing. Respect media-level connection attributes and direction overrides.
- Retain distinct local receive and remote send payload mappings. Validate an
  answer against the offer rather than accepting an unrelated format.
- Add receive-capacity configuration and SDP handling, and enforce negotiated
  send/receive directions. Define rejection, hold, and unsupported-profile
  outcomes without mutating a working session on invalid input.
- Preserve the existing direct `RTP/AVP` mode. Other secure RTP profiles need
  their own explicit support decision; SDP parsing must not imply that their
  keying and transport are implemented.

**Likely files:** `t140/session.go`, a scoped SDP helper, adjacent tests.
**Checkpoint:** two basic sessions exchange text in either offerer role;
asymmetric PTs, rejected media, inactive/one-way modes, media-level addresses,
and offers containing other unbundled media sections behave as documented.
Ignoring another media section must not imply support for its BUNDLE transport.

### Step 5 Add the WebRTC text SDP profile

- [ ] Implement the RFC 8865 description using `m=application`, the SCTP
  association attributes, and a `t140` channel identified by `dcmap`/`dcsa`.
- Use `pion/sdp/v3` to preserve session/media/channel attribute scope. Keep
  local SDP identity and version behavior stable across repeated reads.
- Validate channel identity, role/stream-ID rules, direction, and supported
  parameters. Keep reliable ordered delivery fixed for this profile.
- Stage a remote description before committing it. Define explicit rejection
  for unsupported updates, changed ICE generations, or transport parameters.
- Negotiate bounded receive/message capacities; account for the peer's
  advertised maximum message size and the local implementation's limits.

**Likely files:** `t140/session_webrtc.go`, focused SDP helpers/tests.
**Checkpoint:** offline offer/answer tests pass in both roles, including
missing/mismatched channels, rejected association, malformed attributes, and
multiple scoped media sections. No network connection is needed for these
validation tests.

### Step 6 Assemble the concrete WebRTC session

- [ ] Turn the transport result from Step 2 into `SessionWebrtc`, with
  initialization, SDP exchange, finalization, text I/O, and idempotent close.
- Follow the audio session's non-trickle ICE and configurable network-policy
  pattern. Consume SDP without waiting for the remote application to finish
  its answer exchange; finalize readiness separately.
- Create the SDP-negotiated SCTP channel with the selected stream ID and
  verified delivery settings. Handle WebRTC text/binary message conventions
  deliberately rather than treating arbitrary SCTP payloads as valid text.
- Wire cancellation through ICE, DTLS, SCTP, and blocked reads/writes. Test
  peer-close and initialization-failure cleanup, not only explicit local close.

**Likely files:** `t140/session_webrtc.go`, configuration and data-channel I/O
files, adjacent integration tests. Promote existing SCTP/data-channel modules
to direct dependencies only when production imports require it.
**Checkpoint:** two text-only sessions exchange Unicode and controls in both
directions using caller-exchanged SDP. No audio track, RTP text packet wrapper,
or SIP/WebSIP object is required. Data is not accepted before readiness.

### Step 7 Add bounded chunking, batching, and flow control

- [ ] Apply the API limits selected in Step 1 to queued writes, receive
  buffers, and individual messages. Keep byte limits separate from character
  rates and account for synchronization bytes and text boundaries.
- Chunk large caller writes to the smaller of the configured target and the
  negotiated message limit. For basic RTP, use its packet budget instead.
- Apply per-direction receive-capacity pacing and bounded batching. Keep this
  independent of user display/TTS speed. Define flushing and partial-write
  errors so callers know which input was accepted.
- Verify the pinned SCTP write/blocking behavior instead of assuming that a
  buffered-amount callback alone bounds memory. A saturated queue must unblock
  on progress, cancellation, peer failure, or close.
- Add a multi-message large-response test with a slow receiver. Use a higher
  explicitly advertised WebRTC receive capacity where appropriate; do not
  claim unrestricted bulk output on the basic RFC 4103 path.

**Likely area:** the text writer/batcher and WebRTC data-channel adapter.
**Checkpoint:** a response larger than a single transport message arrives
without corruption or duplication, memory use follows configured bounds, and
backpressure/error behavior is observable. Test timers with controlled clocks
where practical, rather than long sleeps.

### Step 8 Demonstrate interoperability and basic to WebRTC forwarding

- [ ] Add native peer interoperability coverage using Pion in tests, following
  the existing audio test style. Exercise both local-offerer and
  local-answerer roles and verify actual text in both directions.
- Provide a small browser harness with manual SDP exchange, keeping signaling
  deliberately external. Explicitly parse/map negotiated channel parameters
  into the browser API; do not assume the browser generates or consumes the
  `dcmap` application profile automatically.
- Demonstrate basic-session to WebRTC-session forwarding using decoded T.140
  content, never by forwarding RTP headers into the data channel. Verify
  synchronization handling and rate adaptation at this boundary.
- Keep Go example entry points thin under `cmd/<example-name>/main.go`, with
  their reusable session behavior in `t140`.

**Checkpoint:** a real browser can exchange text with the new session, with
the browser/version and manual test result recorded separately from native
tests. Basic and WebRTC sessions use the documented public API. The forwarding
demo stays within the existing lossless/basic-RTP assumptions.

**Milestone A:** both concrete session types are usable without a signaling
dependency. This does not close the existing RTP compliance gaps below.

### Step 9 Make basic RTP ordering and loss explicit

- [ ] Add per-source sequence tracking, duplicate suppression, bounded
  reordering, sequence wraparound, and an explicit missing-text outcome.
- Define source changes, stale packets, and read behavior for unknown payload
  types. Do not feed duplicate or late text back into the application stream.
- Expose enough receive state for later RTCP reporting without coupling the
  WebRTC data-channel path to RTP sequence machinery.

**Likely area:** `t140/rtp_packet_reader.go`, focused source/sequence helpers.
**Checkpoint:** deterministic packet tests cover reorder, duplicate, gap,
wraparound, source reset, and loss before idle. A clean loopback round trip is
not sufficient evidence for this step.

### Step 10 Add the basic RTP protection and endpoint behavior

- [ ] Negotiate `text/red` and implement RFC 2198 redundancy for the intended
  network profile, retaining a clearly named direct-only local-path option.
- Add RTP-specific active/idle scheduling and recovery tests. Preserve empty
  generations and prevent retransmitted redundancy from becoming duplicate
  application text.
- Integrate appropriate RTP/RTCP statistics and endpoint participation. Inspect
  the existing `media.RTPSession` before reusing it: its audio assumptions and
  lifecycle must fit text. Opening an RTCP socket alone is not participation.
- Split this step into RED, scheduling, and RTCP sessions during pair work;
  each has a separate packet-level checkpoint. Keep secure RTP negotiation a
  separately stated scope decision if it was not selected in Step 1.

**Likely area:** focused `t140` RED/scheduler/session files and adjacent tests.
**Checkpoint:** loss recoverable from redundancy is recovered once, remaining
loss is visible, advertised formats match real behavior, and RTCP starts and
stops under the session's ownership contract.

**Milestone B:** the basic path has the RTP reliability/endpoint features
selected for broader interoperability. Validate the published support matrix
against actual peer results before claiming a complete RFC implementation.

### Step 11 Finish the public guide and verify the supported matrix

- [ ] Document defaults, ownership, concurrent-use limits, both session
  lifecycles, errors, large-write behavior, and application-owned playout.
- Update `t140/RFC_COMPLIANCE.md` to distinguish implemented behavior,
  unimplemented features, and interoperability actually exercised. Include the
  difference between the first milestone and the network RTP milestone.
- Record transport failure behavior: reconnecting a T.140 channel does not
  provide transparent replay/resumption. Keep application turn/control events
  and their ordering outside the T.140 wire payload.
- Run focused tests for changed behavior, `go test ./t140`, and
  `go test -race ./t140`. Run `go test ./media` when shared code changed, plus
  the repository's normal broader checks at the integration checkpoint.

**Checkpoint:** the examples and tests support the documented basic/WebRTC
matrix, the user can supply SDP from any signaling protocol, and no signaling
or audio-playout dependency was introduced into the text API.

## Decisions to settle when starting

1. Confirm `Session` / `SessionWebrtc` naming and how closely to align their
   lifecycle signatures while preserving existing basic callers.
2. Set block/stream semantics and concrete byte, queue, receive-capacity, and
   batching defaults. The RTP packet budget and WebRTC message limit differ.
3. Decide the first delivery boundary: Milestone A with the explicit existing
   basic-RTP subset, or continue through Milestone B before calling basic RTP
   network-ready. Neither milestone implements signaling.
4. Decide whether DCEP channel establishment is a later compatibility feature.
   The planned initial path is explicit SDP-negotiated T.140. Do not silently
   switch negotiation methods when a peer omits the required application data.
5. Keep future audio sharing explicit: separate transport-owning structs are
   the simpler initial design, but same-PeerConnection audio upgrade requires
   a later transport/SDP coordinator rather than simply constructing both.

## Protocol references

- [RFC 4103](https://www.rfc-editor.org/rfc/rfc4103.html): RTP text format,
  network protection, SDP, and automated-transmission constraints. In
  particular, Section 9 restricts machine-generated bulk output on this path.
- [RFC 2198](https://www.rfc-editor.org/rfc/rfc2198.html): RTP redundancy.
- [RFC 3550](https://www.rfc-editor.org/rfc/rfc3550.html): RTP/RTCP behavior.
- [RFC 8831](https://www.rfc-editor.org/rfc/rfc8831.html): data-channel transport,
  message boundaries, and delivery behavior.
- [RFC 8841](https://www.rfc-editor.org/rfc/rfc8841.html): SCTP association SDP
  and message-size attributes.
- [RFC 8864](https://www.rfc-editor.org/rfc/rfc8864.html): SDP channel negotiation
  and stream identifier management.
- [RFC 8865](https://www.rfc-editor.org/rfc/rfc8865.html): the T.140 data-channel
  profile, including direction, capacity, buffering, and gateway guidance.
- [ITU-T T.140](https://www.itu.int/rec/T-REC-T.140/en): text controls and
  presentation rules underlying both transports.
