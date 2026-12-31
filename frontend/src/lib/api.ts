// The one place the interface talks to the server's JSON API. Each module in
// api/ parses its answers once, with Valibot schemas, into closed unions, so a
// screen can't mistake a failure for an empty list.

export { isMarked, MARKER, type ApiResult, type Fetch } from "./api/http.js";

export {
  getSession,
  getSignInState,
  setUp,
  signIn,
  signOut,
  type SessionInfo,
  type SetupResult,
  type SignInOffer,
  type SignInResult,
  type SignInState,
} from "./api/session.js";

export {
  attachmentAddress,
  getMessage,
  getMessageContent,
  getMessageText,
  listMessages,
  listProcessingProblems,
  MessageSchema,
  previewAddress,
  selectAllMessages,
  selectAllProcessingProblems,
  type Attachment,
  type AttachmentKind,
  type ContentFailure,
  type ContentResult,
  type DateReason,
  type Message,
  type MessageContent,
  type MessageHistory,
  type MessagePage,
  type MessageProblem,
  type Observation,
  type ParsedMessage,
  type ProblemKind,
  type Processing,
  type RecipientType,
  type RedirectionKind,
  type Sender,
} from "./api/messages.js";

export {
  accessLogFileAddress,
  listAccessRecords,
  type AccessAccount,
  type AccessLogResult,
  type AccessOutcome,
  type AccessQuery,
  type AccessRecord,
} from "./api/access-log.js";

export {
  deleteMessage,
  problemOperation,
  type ProblemAction,
  type ProblemOperation,
} from "./api/operations.js";

export {
  SEARCH_FIELDS,
  SEARCH_MAX_PAGE,
  searchMessages,
  selectAllResults,
  startRebuild,
  type RebuildResult,
  type SearchField,
  type SearchPage,
  type SearchQuery,
  type SearchResult,
  type SearchSelection,
} from "./api/search.js";

export {
  ExportRecordSchema,
  readExport,
  startExport,
  type ExportRecord,
  type ExportRefusal,
  type FailedOriginal,
  type StartExportResult,
  type StopReason,
  type UnavailableReason,
} from "./api/exports.js";

export {
  getStatus,
  startIntegrityCheck,
  type FailureCategory,
  type FailureCause,
  type FailureDetail,
  type FailureEvent,
  type IndexingState,
  type IntegrityCheck,
  type IntegrityCounts,
  type IntegrityStopCause,
  type LicenseStatus,
  type NeedsRebuildCause,
  type RefusedDeliveries,
  type SearchOperation,
  type SearchState,
  type SearchStatus,
  type SmtpStatus,
} from "./api/status.js";

export {
  addImapSource,
  addOAuthSource,
  checkImapSource,
  checkNewImapSource,
  editImapSource,
  finishOAuthSignIn,
  IMAP_SOURCE_STATES,
  listSources,
  pauseImapSource,
  readImapSource,
  readOAuthClient,
  removeImapSource,
  resumeImapSource,
  saveOAuthClient,
  startOAuthSignIn,
  SYNC_CATEGORIES,
  syncImapSource,
  type CollectionCategory,
  type Connection,
  type ConnectionChange,
  type ImapSource,
  type ImapSourceChange,
  type ImapSourceDetail,
  type ImapSourceField,
  type ImapSourceState,
  type MessageProblemCategory,
  type NewImapSourceResult,
  type OAuthMailbox,
  type OAuthResult,
  type ProblemCounts,
  type ProblemList,
  type Security,
  type ServerFolder,
  type SignInKind,
  type SmtpSource,
  type SourceProblemCategory,
  type SyncCategory,
  type SyncFailure,
} from "./api/sources.js";

export {
  addSmtpSource,
  editSmtpSource,
  readSmtpSource,
  removeSmtpSource,
  replaceSmtpAddress,
  type RefusalReason,
  type SmtpSourceDetail,
  type SmtpSourceField,
  type SmtpSourceInput,
} from "./api/smtp-sources.js";
