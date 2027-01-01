import { keepPreviousData, queryOptions } from "@tanstack/react-query";
import { apiFetch } from "@vantigo/frontend-api-client";
import { appUrl } from "@vantigo/frontend-shell";
import type { ChannelType } from "./channels";
import type { MessengerLink } from "./contact-links";
import { request } from "./request";

export type ConversationStatus = "open" | "closed" | "archived";
export type Participant = {
  id: string;
  channelId: string;
  address: string;
  displayName: string | null;
  contactId: number | null;
};
export type Tag = { id: string; name: string; color: string | null };
export type Attachment = {
  id: string;
  fileName: string;
  contentType: string;
  sizeBytes: number;
  contentId: string | null;
  scanStatus: string;
  isInline: boolean;
  createdAt: string;
  downloadAvailable: boolean;
  downloadPath: string;
  /** "file", or "card" for the image of one of the message's cards, which the carousel shows and the file list does not. */
  role?: "file" | "card";
};
export type AttachmentUpload = {
  id: string;
  fileName: string;
  contentType: string;
  sizeBytes: number;
  scanStatus: string;
  isInline: boolean;
  expiresAt: string;
  ready: boolean;
};
export type ReplyRecipients = {
  canReply: boolean;
  canReplyAll: boolean;
  replyTo: string | null;
  replyAllCc: Participant[];
};
export type Delivery = {
  id: string;
  destination: string;
  recipientType: string;
  status: string;
  attempts: number;
  error: string | null;
  acceptedAt: string | null;
};
/** One answer option of a message, or one choice of a card: an id unique within the message, and the title the person sees. */
export type MessageChoice = { id: string; title: string };
export type MessageCard = {
  title: string;
  subtitle?: string | null;
  /** The card's image, an attachment of role card (response only). */
  attachmentId?: string | null;
  /** The product image the card shows, copied when the reply is made (request only; design N16). */
  productImageId?: number | null;
  choices?: MessageChoice[] | null;
};
/** What a message on a Messenger channel carries beside its text (Messenger design N4). */
export type MessageComponents = {
  answerOptions?: MessageChoice[] | null;
  shareEmail?: boolean | null;
  cards?: MessageCard[] | null;
};
/** The answer an inbound message is, to an option of an earlier message (design N5). */
export type MessageAnswer = {
  messageId: string;
  choiceId: string;
  title: string;
  /** The product a card's choice was about, for an answer to a card of a product the message attached (design N17). */
  product?: { productId: number; name: string; attachmentId?: string | null } | null;
};
/** What a message on a channel may carry, as its provider says (design N4). */
export type ComponentLimits = {
  maxText: number;
  maxAnswerOptions: number;
  maxAnswerTitle: number;
  shareEmail: boolean;
  maxCards: number;
  maxCardChoices: number;
  maxCardTitle: number;
  maxCardSubtitle: number;
  maxChoiceTitle: number;
  /** The largest file one message carries, in bytes; absent when the provider names none. */
  maxAttachmentBytes?: number;
};
/** Whether a reply may be sent in a Messenger conversation now (design N6). */
export type ReplyWindow = {
  state: "open" | "human_agent" | "closed";
  closesAt: string | null;
};
export type ConversationMessage = {
  id: string;
  direction: "inbound" | "outbound" | "internal_note";
  participant: Participant | null;
  authorUserId: string | null;
  subject: string | null;
  textBody: string | null;
  htmlBody: string | null;
  occurredAt: string;
  createdAt: string;
  attachments: Attachment[];
  deliveries: Delivery[];
  /** An inbound message an automatic system sent — an out-of-office answer, a bounce, a list. */
  autoSubmitted?: boolean;
  /** An inbound message Vantigo could not read; its original is downloadable. */
  unreadable?: boolean;
  /** Where the original as it was received is downloaded; null for every message but an inbound one. */
  rawDownloadPath?: string | null;
  sendAs?: "channel" | "personal" | null;
  fromAddress?: string | null;
  fromDisplayName?: string | null;
  replyToAddress?: string | null;
  /** What the message carries beside its text; null for an e-mail message. */
  components?: MessageComponents | null;
  /** The answer an inbound message of a Messenger conversation is. */
  answerTo?: MessageAnswer | null;
  /** An outbound message sent from the platform itself, imported into the thread. */
  echo?: boolean;
};
export type PersonalSender = {
  available: boolean;
  reason: string | null;
  errorCode: string | null;
  address: string | null;
  displayName: string | null;
  /** The personal mailbox provider's name ("Outlook"), for "Send from my address". */
  providerDisplayName?: string | null;
};
export type ConversationListItem = {
  id: string;
  channelId: string;
  /** The type of the conversation's channel; absent in an answer from before Messenger, which is e-mail. */
  channelType?: ChannelType;
  subject: string | null;
  status: ConversationStatus;
  assignedUserId: string | null;
  /** The assignee's display name; null when unassigned or the user is no longer known. */
  assignedUserName?: string | null;
  customerId: number | null;
  customerAssociationSource: string | null;
  suggestedCustomerId: number | null;
  candidateCustomerIds: number[];
  lastActivityAt: string;
  previewText: string | null;
  participants: Participant[];
  unread: boolean;
  tags: Tag[];
};
export type ConversationDetail = ConversationListItem & {
  suggestedCustomerConfidence: number | null;
  suggestedCustomerReasoning: string | null;
  createdAt: string;
  messages: ConversationMessage[];
  lastReadAt: string | null;
  replyRecipients: ReplyRecipients;
  /** The channel's budget in bytes of MIME (a Microsoft 365 channel's); null for SMTP. */
  maxMessageBytes?: number | null;
  /** The attachments the channel takes, in bytes as the files are, rounded down to 0.1 MB; null for SMTP. */
  maxAttachmentBytes?: number | null;
  channelAddress?: string;
  channelDisplayName?: string | null;
  personalSender?: PersonalSender;
  /** What a message on a Messenger conversation may carry; null on a channel that takes no components. */
  componentLimits?: ComponentLimits | null;
  /** A Messenger conversation's reply window; null for e-mail. */
  replyWindow?: ReplyWindow | null;
  /** A Messenger conversation's participant and its contact link (design N20, N21); null for e-mail. */
  messengerLink?: MessengerLink | null;
};
export type AiDraftResponse = {
  interactionId: string;
  subject: string | null;
  text: string;
  productDataUsed: boolean;
  notice: string;
};
export type AiCustomerSuggestionResponse = {
  interactionId: string;
  customerId: number | null;
  confidence: number | null;
  rationale: string | null;
  outcome: string;
};
export type Page<T> = {
  data: T[];
  pagination: {
    page: number;
    pageSize: number;
    totalCount: number;
    totalPages: number;
    hasNextPage: boolean;
    hasPreviousPage: boolean;
  };
};
export type ConversationFilters = {
  page?: number;
  pageSize?: number;
  status?: ConversationStatus;
  /** A user id, "me" for the caller or "none" for the unassigned. */
  assignedUserId?: string;
  tagId?: string;
  customerId?: number;
  unreadOnly?: boolean;
};

const queryString = (filters: ConversationFilters) => {
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(filters))
    if (value !== undefined && value !== "") params.set(key, String(value));
  const query = params.toString();
  return query ? `?${query}` : "";
};
export const conversationsQueryOptions = (filters: ConversationFilters = {}) =>
  queryOptions({
    queryKey: ["conversations", filters],
    queryFn: ({ signal }) =>
      request<Page<ConversationListItem>>(`/api/v1/communications/conversations${queryString(filters)}`, { signal }),
    placeholderData: keepPreviousData,
  });
export const conversationQueryOptions = (id: string) =>
  queryOptions({
    queryKey: ["conversation", id],
    queryFn: ({ signal }) =>
      request<ConversationDetail>(`/api/v1/communications/conversations/${encodeURIComponent(id)}`, { signal }),
    enabled: Boolean(id),
  });
/** The caller's unread open conversations, and those assigned to them (Messenger design N27). */
export type InboxCounts = { unread: number; assignedToMeUnread: number };
export const inboxCountsQueryKey = ["inbox-counts"] as const;
export const inboxCountsQueryOptions = (options: { enabled?: boolean; refetchInterval?: number | false } = {}) =>
  queryOptions({
    queryKey: inboxCountsQueryKey,
    queryFn: ({ signal }) => request<InboxCounts>("/api/v1/communications/inbox/counts", { signal }),
    enabled: options.enabled ?? true,
    refetchInterval: options.refetchInterval ?? false,
    refetchOnWindowFocus: true,
  });
/** A user a conversation may be assigned to (design V2). */
export type AssignableUser = { userId: string; displayName: string; kind?: "person" | "agent" };
export const assignableUsersQueryOptions = (query = "") =>
  queryOptions({
    queryKey: ["communications-assignable-users", query],
    queryFn: ({ signal }) =>
      request<AssignableUser[]>(
        `/api/v1/communications/assignable-users${query ? `?query=${encodeURIComponent(query)}` : ""}`,
        { signal },
      ),
    placeholderData: keepPreviousData,
    staleTime: 60_000,
  });
export const personalSenderQueryOptions = () =>
  queryOptions({
    queryKey: ["communications-personal-sender"],
    queryFn: ({ signal }) => request<PersonalSender>("/api/v1/communications/personal-sender", { signal }),
  });

export const markConversationRead = (id: string) =>
  request<void>(`/api/v1/communications/conversations/${encodeURIComponent(id)}/read`, { method: "POST" });
export const replyToConversation = (
  id: string,
  body: {
    textBody?: string;
    htmlBody?: string;
    subject?: string;
    replyMode: "reply" | "reply_all";
    attachmentIds?: string[];
    sendFromPersonal?: boolean;
    components?: MessageComponents;
  },
  idempotencyKey: string,
) =>
  request<{ conversationId: string; messageId: string | null; status: string; idempotencyKey: string | null }>(
    `/api/v1/communications/conversations/${encodeURIComponent(id)}/reply`,
    {
      method: "POST",
      headers: { "Content-Type": "application/json", "Idempotency-Key": idempotencyKey },
      body: JSON.stringify(body),
    },
  );
export const createConversation = (
  body: {
    channelId?: string;
    customerId?: number;
    subject: string;
    textBody?: string;
    htmlBody?: string;
    to?: { email: string }[];
    cc?: { email: string }[];
    sendFromPersonal?: boolean;
  },
  idempotencyKey: string,
) =>
  request<{ conversationId: string; messageId: string | null; status: string }>(
    "/api/v1/communications/conversations",
    {
      method: "POST",
      headers: { "Content-Type": "application/json", "Idempotency-Key": idempotencyKey },
      body: JSON.stringify(body),
    },
  );
export const retryMessage = (conversationId: string, messageId: string) =>
  request<void>(
    `/api/v1/communications/conversations/${encodeURIComponent(conversationId)}/messages/${encodeURIComponent(messageId)}/retry`,
    { method: "POST" },
  );
export const stageConversationAttachment = (conversationId: string, file: File, idempotencyKey: string) => {
  const body = new FormData();
  body.append("file", file);
  return request<AttachmentUpload>(
    `/api/v1/communications/conversations/${encodeURIComponent(conversationId)}/attachments`,
    { method: "POST", headers: { "Idempotency-Key": idempotencyKey }, body },
  );
};
export const attachmentDownloadUrl = (path: string) => path;
/** The original message as it was received, a .eml file to save; Vantigo never renders it. */
export const rawMessageDownloadUrl = (path: string) => path;
export const attachmentUploadStatusQueryOptions = (conversationId: string, attachmentId: string) =>
  queryOptions({
    queryKey: ["conversation-attachment-upload", conversationId, attachmentId],
    queryFn: ({ signal }) =>
      request<AttachmentUpload>(
        `/api/v1/communications/conversations/${encodeURIComponent(conversationId)}/attachments/${encodeURIComponent(attachmentId)}`,
        { signal },
      ),
    enabled: Boolean(conversationId && attachmentId),
    refetchInterval: (query) => (["pending", "scanning"].includes(query.state.data?.scanStatus ?? "") ? 2000 : false),
  });
/** Adds an internal note; `mentions` are the ids of the users it mentions (design V32). */
export const addConversationNote = (id: string, textBody: string, mentions: string[] = []) =>
  request<{ conversationId: string; messageId: string | null; status: string }>(
    `/api/v1/communications/conversations/${encodeURIComponent(id)}/notes`,
    {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(mentions.length > 0 ? { textBody, mentions } : { textBody }),
    },
  );
export const updateConversation = (
  id: string,
  body: { status?: ConversationStatus; assignedUserId?: string | null; customerId?: number | null },
) =>
  request<
    Pick<
      ConversationDetail,
      | "id"
      | "status"
      | "assignedUserId"
      | "customerId"
      | "customerAssociationSource"
      | "suggestedCustomerId"
      | "candidateCustomerIds"
    >
  >(`/api/v1/communications/conversations/${encodeURIComponent(id)}`, {
    method: "PATCH",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
export const addTag = (conversationId: string, tagId: string) =>
  request<void>(`/api/v1/communications/conversations/${conversationId}/tags/${tagId}`, { method: "PUT" });
export const removeTag = (conversationId: string, tagId: string) =>
  request<void>(`/api/v1/communications/conversations/${conversationId}/tags/${tagId}`, { method: "DELETE" });
export const tagsQueryOptions = () =>
  queryOptions({
    queryKey: ["communication-tags"],
    queryFn: ({ signal }) => request<Tag[]>("/api/v1/communications/tags", { signal }),
  });
export const createTag = (body: { name: string; color?: string }) =>
  request<Tag>("/api/v1/communications/tags", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
export const draftConversationWithAi = (
  id: string,
  body: { tone: "concise" | "friendly" | "formal"; instruction: string },
) =>
  request<AiDraftResponse>(`/api/v1/communications/conversations/${encodeURIComponent(id)}/ai/draft`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
export const suggestConversationCustomerWithAi = (id: string) =>
  request<AiCustomerSuggestionResponse>(
    `/api/v1/communications/conversations/${encodeURIComponent(id)}/ai/customer-suggestion`,
    { method: "POST" },
  );

/** Only use when the API has supplied sanitized HTML. The sandbox prevents scripts, forms, popups and network access. */
export const safeHtmlSrcDoc = (html: string) =>
  `<!doctype html><meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src data:; style-src 'unsafe-inline'"><style>:root{color-scheme:light}body{font:14px system-ui;color:#253248;margin:0;line-height:1.55}img{max-width:100%}</style>${html}`;

/** The image types an inline image is shown as, and the largest one, in bytes. */
export const inlineImageTypes = ["image/png", "image/gif", "image/jpeg", "image/webp"];
export const inlineImageMaxBytes = 2 * 1024 * 1024;

const isInlineImageType = (contentType: string) =>
  inlineImageTypes.includes(contentType.split(";")[0]?.trim().toLowerCase() ?? "");

/**
 * Fetches one of a message's inline images as a data: URI, by the page — same origin, the session's
 * cookie — since the sandboxed iframe can load none: null when it is not an allowed image or too large.
 */
export const fetchInlineImage = async (path: string, signal?: AbortSignal): Promise<string | null> => {
  const response = await apiFetch(appUrl(path), { credentials: "include", signal });
  if (!response.ok) return null;
  const contentType = response.headers.get("Content-Type") ?? "";
  if (!isInlineImageType(contentType)) return null;
  const bytes = new Uint8Array(await response.arrayBuffer());
  if (bytes.byteLength > inlineImageMaxBytes) return null;
  let binary = "";
  for (let offset = 0; offset < bytes.length; offset += 0x8000)
    binary += String.fromCharCode(...bytes.subarray(offset, offset + 0x8000));
  return `data:${contentType.split(";")[0]?.trim().toLowerCase()};base64,${btoa(binary)}`;
};

/**
 * The sanitized HTML with the message's own inline images — its cid: parts, which the server points at
 * their download path — turned into data: URIs, so the iframe's sandbox and CSP stay as they are. Only
 * the message's own attachments the HTML names, of an allowed image type and size are fetched; any other image stays
 * as the server wrote it, and the CSP refuses it.
 */
export const inlineImages = async (
  html: string,
  attachments: Attachment[],
  fetchImage: (path: string) => Promise<string | null> = fetchInlineImage,
): Promise<string> => {
  const images = attachments.filter(
    (file) =>
      file.downloadAvailable &&
      file.sizeBytes <= inlineImageMaxBytes &&
      isInlineImageType(file.contentType) &&
      html.includes(`src="${file.downloadPath}"`),
  );
  const fetched = await Promise.all(
    images.map(async (file) => [file.downloadPath, await fetchImage(file.downloadPath).catch(() => null)] as const),
  );
  return fetched.reduce(
    (result, [path, uri]) => (uri ? result.replaceAll(`src="${path}"`, `src="${uri}"`) : result),
    html,
  );
};
