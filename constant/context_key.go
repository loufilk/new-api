package constant

const (
	CanvasLinkSecretHeader = "X-Canvas-Link-Secret"
	// CanvasLinkProofHeader carries a per-key proof derived from the canvas link
	// secret; the secret itself is only sent to the exchange endpoint.
	CanvasLinkProofHeader = "X-Canvas-Link-Proof"
)

type ContextKey string

const (
	// Only the server-owned, confirmed model-test ingress sets this flag.
	ContextKeyModelTestSingleAttempt ContextKey = "model_test_single_attempt"
	ContextKeyKeyDiagnosticTokenID   ContextKey = "key_diagnostic_token_id"
	ContextKeyKeyDiagnosticAuthority ContextKey = "key_diagnostic_authority"
	ContextKeyModelTestOutputLimit   ContextKey = "model_test_output_limit"
	ContextKeyTokenCountMeta         ContextKey = "token_count_meta"
	ContextKeyPromptTokens           ContextKey = "prompt_tokens"
	ContextKeyEstimatedTokens        ContextKey = "estimated_tokens"

	ContextKeyOriginalModel      ContextKey = "original_model"
	ContextKeyErrorUpstreamModel ContextKey = "error_upstream_model"
	ContextKeyErrorModelVariants ContextKey = "error_model_variants"
	ContextKeyGatewayIngressTime ContextKey = "gateway_ingress_time"
	ContextKeyRequestStartTime   ContextKey = "request_start_time"
	// The Responses handler owns the SSE error response, even when the client
	// disconnected or a write failed. Do not retry or append a JSON HTTP error.
	ContextKeyResponsesStreamErrorHandled ContextKey = "responses_stream_error_handled"
	// A failed native non-stream response has confirmed output or usage to
	// settle. Other adaptors may return an empty Usage alongside an error.
	ContextKeyResponsesPartialUsage ContextKey = "responses_partial_usage"
	// ContextKeyStreamErrorHandled marks a non-Responses SSE failure that has
	// already emitted an in-band protocol error. The outer relay must still
	// record the request as failed, but must not append a JSON HTTP error or retry
	// after partial output has reached the client.
	ContextKeyStreamErrorHandled ContextKey = "stream_error_handled"
	// ContextKeyClientBodyReleased marks a streaming request whose stored client
	// body was closed early once the first real event reached the client.
	ContextKeyClientBodyReleased ContextKey = "client_body_released"
	// ContextKeyRequestPluginNeedsClientBody marks a request whose plugin plan
	// has installed a response capture and will read the stored client body in Report.
	ContextKeyRequestPluginNeedsClientBody ContextKey = "request_plugin_needs_client_body"

	/* token related keys */
	ContextKeyTokenUnlimited          ContextKey = "token_unlimited_quota"
	ContextKeyTokenKey                ContextKey = "token_key"
	ContextKeyTokenId                 ContextKey = "token_id"
	ContextKeyTokenGroup              ContextKey = "token_group"
	ContextKeyOriginTasks             ContextKey = "origin_tasks"
	ContextKeyChannelConstraints      ContextKey = "channel_constraints"
	ContextKeyTokenModelLimitEnabled  ContextKey = "token_model_limit_enabled"
	ContextKeyTokenModelLimit         ContextKey = "token_model_limit"
	ContextKeyTokenCrossGroupRetry    ContextKey = "token_cross_group_retry"
	ContextKeyTokenAutoGroups         ContextKey = "token_auto_groups"
	ContextKeyTokenSmartRouting       ContextKey = "token_smart_routing"
	ContextKeyTokenRoutingStrategy    ContextKey = "token_routing_strategy"
	ContextKeyTokenNoRetryWithinGroup ContextKey = "token_no_retry_within_group"

	/* channel related keys */
	ContextKeyChannelId                ContextKey = "channel_id"
	ContextKeyChannelName              ContextKey = "channel_name"
	ContextKeyChannelCreateTime        ContextKey = "channel_create_time"
	ContextKeyChannelBaseUrl           ContextKey = "base_url"
	ContextKeyChannelType              ContextKey = "channel_type"
	ContextKeyChannelSetting           ContextKey = "channel_setting"
	ContextKeyChannelOtherSetting      ContextKey = "channel_other_setting"
	ContextKeyChannelParamOverride     ContextKey = "param_override"
	ContextKeyChannelHeaderOverride    ContextKey = "header_override"
	ContextKeyChannelOrganization      ContextKey = "channel_organization"
	ContextKeyChannelAutoBan           ContextKey = "auto_ban"
	ContextKeyChannelModelMapping      ContextKey = "model_mapping"
	ContextKeyChannelStatusCodeMapping ContextKey = "status_code_mapping"
	ContextKeyChannelIsMultiKey        ContextKey = "channel_is_multi_key"
	ContextKeyChannelMultiKeyIndex     ContextKey = "channel_multi_key_index"
	ContextKeyChannelKey               ContextKey = "channel_key"
	// ChannelEgressAttempt changes at each channel binding, even
	// when retrying the same channel with another enabled credential.
	ContextKeyChannelEgressAttempt ContextKey = "channel_egress_attempt"
	// ContextKeyProviderPlugin holds the jsplugin.PinnedPlugin whose relay
	// routes serve this request on a task plugin channel.
	ContextKeyProviderPlugin ContextKey = "provider_plugin"

	// ContextKeyUpstreamRequestOrigin is the scheme and host of the last upstream
	// request, which differs from the base URL for absolute Advanced Custom routes
	// and for adaptors that build official endpoints themselves.
	ContextKeyUpstreamRequestOrigin ContextKey = "upstream_request_origin"

	// Attempted records entry into the current HTTP call or WebSocket business
	// message write, not provider acceptance. Delivery may still be unknown.
	ContextKeyUpstreamRequestAttempted ContextKey = "upstream_request_attempted"
	// Unsent retains typed DNS/dial evidence before errors are sanitized, and
	// distinguishes a WebSocket handshake from a submitted business message.
	ContextKeyUpstreamRequestUnsent ContextKey = "upstream_request_unsent"
	// SubmissionPending retains an accepted, potentially billable step of a
	// provider request chain until its final usage is known. A later poll's
	// no-send evidence or rejection cannot prove that earlier submission unused.
	// Reset it only when starting a new relay attempt, never per HTTP step.
	ContextKeyUpstreamSubmissionPending ContextKey = "upstream_submission_pending"
	// Decode failure is a local fact, distinct from a provider error with the
	// same code. A malformed HTTP 200 body does not prove generation was unused.
	ContextKeyUpstreamResponseDecodeFailed ContextKey = "upstream_response_decode_failed"
	ContextKeyUpstreamExplicitRejection    ContextKey = "upstream_explicit_rejection"
	// UsageIncomplete records observed work whose retained snapshot cannot price all of it.
	ContextKeyUpstreamResponseUsageIncomplete ContextKey = "upstream_response_usage_incomplete"
	// UsageUnconfirmed reports a normal terminal whose provider usage is not
	// authoritative. Strict reservation may require review without changing the
	// legacy successful-settlement policy or its locally counted usage marker.
	ContextKeyUpstreamResponseUsageUnconfirmed ContextKey = "upstream_response_usage_unconfirmed"

	ContextKeyCanvasGroups        ContextKey = "canvas_groups"
	ContextKeyAutoGroup           ContextKey = "auto_group"
	ContextKeyAutoGroupIndex      ContextKey = "auto_group_index"
	ContextKeyAutoGroupRetryIndex ContextKey = "auto_group_retry_index"

	/* user related keys */
	ContextKeyUserId      ContextKey = "id"
	ContextKeyUserSetting ContextKey = "user_setting"
	ContextKeyUserQuota   ContextKey = "user_quota"
	ContextKeyUserStatus  ContextKey = "user_status"
	ContextKeyUserEmail   ContextKey = "user_email"
	ContextKeyUserGroup   ContextKey = "user_group"
	ContextKeyUsingGroup  ContextKey = "group"
	ContextKeyUserName    ContextKey = "username"

	ContextKeyLocalCountTokens ContextKey = "local_count_tokens"

	ContextKeySystemPromptOverride ContextKey = "system_prompt_override"

	// ContextKeyFileSourcesToCleanup stores file sources that need cleanup when request ends
	ContextKeyFileSourcesToCleanup ContextKey = "file_sources_to_cleanup"

	// ContextKeyAdminRejectReason stores an admin-only reject/block reason extracted from upstream responses.
	// It is not returned to end users, but can be persisted into consume/error logs for debugging.
	ContextKeyAdminRejectReason ContextKey = "admin_reject_reason"

	// ContextKeyLanguage stores the user's language preference for i18n
	ContextKeyLanguage             ContextKey = "language"
	ContextKeyIsStream             ContextKey = "is_stream"
	ContextKeyResponseStreamStatus ContextKey = "response_stream_status"
	// ContextKeyConsumeLog holds the *model.RecordConsumeLogParams of the
	// request's last consume log, which request plugin report hooks read.
	ContextKeyConsumeLog ContextKey = "consume_log"

	// ContextKeyAuditLogged marks that the current request has already recorded
	// a manage/operation audit log inside the handler. When set, the admin-audit
	// fallback in authHelper (finishAdminAudit) skips its record to avoid
	// duplicate entries.
	ContextKeyAuditLogged ContextKey = "audit_logged"

	// ContextKeyTokenAuditParams contains only the API token operation's safe metadata.
	ContextKeyTokenAuditParams ContextKey = "token_audit_params"
	// ContextKeyTokenAuditSucceeded disambiguates token responses that exceed the audit buffer.
	ContextKeyTokenAuditSucceeded ContextKey = "token_audit_succeeded"

	// ContextKeyChannelTest marks an administrator-triggered channel test. Its
	// synthetic request carries no end-user credential, so the client privacy
	// boundary must not rewrite the upstream model or scrub diagnostics.
	ContextKeyChannelTest ContextKey = "channel_test"
)
