// Shapes of the console API (/console/v1/), mirroring docs/reference/console-api.md.

export type Locale = 'ar' | 'en';

export interface Limits {
  servers: number;
  maxServiceAccountKeys: number;
  deletedRetentionDays: number;
}

export interface Status {
  setupRequired: boolean;
  signupOpen: boolean;
  version: string;
  limits: Limits;
}

export interface Account {
  id: string;
  email: string;
  displayName: string;
  locale: Locale;
  createTime: string;
}

export interface Login {
  account: Account;
  csrfToken: string;
  expireTime: string;
}

export interface Me {
  account: Account;
  csrfToken?: string;
}

export interface Session {
  id: string;
  current: boolean;
  ip?: string;
  userAgent?: string;
  createTime: string;
  lastSeenTime: string;
  expireTime: string;
}

export interface Token {
  id: string;
  name: string;
  prefix: string;
  createTime: string;
  lastUsedTime?: string;
  expireTime?: string;
  /** The plaintext token, present only in the response that created it. */
  token?: string;
}

export type ResourceState = 'ACTIVE' | 'DELETED';

export interface Project {
  name: string;
  projectId: string;
  projectNumber: string;
  displayName: string;
  state: ResourceState;
  etag: string;
  authDomain: string;
  storageBucket: string;
  createTime: string;
  updateTime: string;
  deleteTime?: string;
  expireTime?: string;
}

export interface Page {
  nextPageToken: string;
}

export interface ProjectIdCheck {
  projectId: string;
  valid: boolean;
  available: boolean;
}

export interface AuditEntry {
  id: string;
  time: string;
  actorType: 'account' | 'service_account';
  actorId?: string;
  action: string;
  target?: string;
  result: string;
  ip?: string;
  details: Record<string, unknown>;
}

export type Platform = 'WEB' | 'IOS' | 'ANDROID';

export interface App {
  name: string;
  appId: string;
  platform: Platform;
  displayName: string;
  packageName?: string;
  bundleId?: string;
  apiKeyId?: string;
  state: ResourceState;
  etag: string;
  createTime: string;
  updateTime: string;
  deleteTime?: string;
  expireTime?: string;
}

export interface NewApp {
  platform: Platform;
  displayName?: string;
  packageName?: string;
  bundleId?: string;
}

export interface ShaCertificate {
  name: string;
  id: string;
  shaHash: string;
  certType: 'SHA_1' | 'SHA_256';
}

export interface AndroidApplication {
  sha1Fingerprint: string;
  packageName: string;
}

export interface Restrictions {
  browserKeyRestrictions?: { allowedReferrers: string[] };
  serverKeyRestrictions?: { allowedIps: string[] };
  androidKeyRestrictions?: { allowedApplications: AndroidApplication[] };
  iosKeyRestrictions?: { allowedBundleIds: string[] };
  apiTargets?: { service: string }[];
}

export interface ApiKey {
  name: string;
  uid: string;
  keyString: string;
  displayName: string;
  restrictions: Restrictions;
  state: 'ACTIVE' | 'DISABLED';
  platform?: Platform;
  rotatedFrom?: string;
  etag: string;
  createTime: string;
  updateTime: string;
}

export interface ServiceAccount {
  name: string;
  id: string;
  email: string;
  uniqueId: string;
  displayName: string;
  disabled: boolean;
  createTime: string;
}

export interface ServiceAccountKey {
  keyId: string;
  keyAlgorithm: string;
  validAfterTime: string;
  validBeforeTime?: string;
  disabled: boolean;
  createTime: string;
}

export interface FlutterSelection {
  web?: string;
  android?: string;
  ios?: string;
}

// Auth: a project's users, sign-in settings, providers and email (docs/reference/console-api.md).

export interface AuthProviderInfo {
  providerId: string;
  email?: string;
}

export interface AuthUser {
  uid: string;
  email?: string;
  emailVerified: boolean;
  displayName?: string;
  photoUrl?: string;
  disabled: boolean;
  providers: AuthProviderInfo[];
  /** The custom claims object as JSON text. */
  customClaims?: string;
  hasPassword: boolean;
  createTime: string;
  lastSignInTime?: string;
  lastRefreshTime?: string;
  tokensValidAfterTime: string;
}

export interface NewAuthUser {
  uid?: string;
  email?: string;
  password?: string;
  displayName?: string;
}

export interface AuthUserUpdate {
  email?: string;
  password?: string;
  displayName?: string;
  photoUrl?: string;
  emailVerified?: boolean;
  disabled?: boolean;
  customClaims?: string;
}

/** Values no setting changes, shown for reference (seconds unless named otherwise). */
export interface AuthLimits {
  idTokenLifetimeSeconds: number;
  sessionCookieMaxSeconds: number;
  signingKeyRotationDays: number;
  requestsPerMinute: number;
  requestBurst: number;
  signUpsPerMinute: number;
  signUpBurst: number;
  passwordFailures: number;
  passwordFailureWindowSeconds: number;
  passwordBackoffMaxSeconds: number;
  /** How long the link of each kind of email stays valid. */
  emailCodeLifetimeSeconds: Partial<Record<EmailTemplateType, number>>;
}

export type PasswordEnforcement = 'OFF' | 'ENFORCE';

export interface AuthConfig {
  passwordEnabled: boolean;
  anonymousEnabled: boolean;
  clientSignupEnabled: boolean;
  enumerationProtection: boolean;
  authorizedDomains: string[];
  passwordMinLength: number;
  passwordRequireLowercase: boolean;
  passwordRequireUppercase: boolean;
  passwordRequireNumeric: boolean;
  passwordRequireSymbol: boolean;
  passwordEnforcement: PasswordEnforcement;
  appName: string;
  updateTime: string;
  limits: AuthLimits;
}

export type AuthConfigUpdate = Partial<Omit<AuthConfig, 'updateTime' | 'limits'>>;

export type SigningKeyPurpose = 'id_token' | 'session_cookie';

export interface SigningKey {
  kid: string;
  purpose: SigningKeyPurpose;
  state: 'next' | 'active' | 'retired';
  createTime: string;
  activateTime?: string;
  retireTime?: string;
}

/** A federated provider. Secrets are write-only: the server says only whether one is saved. */
export interface FederatedProvider {
  providerId: 'google.com' | 'apple.com';
  enabled: boolean;
  clientId?: string;
  clientSecretSet?: boolean;
  servicesId?: string;
  teamId?: string;
  keyId?: string;
  privateKeySet?: boolean;
}

export interface FederatedProviders {
  /** Where Google and Apple send users back; registered with each of them. */
  redirectUri: string;
  /** Google, then Apple. */
  providers: FederatedProvider[];
}

/** An empty secret clears it. */
export interface FederatedProviderUpdate {
  enabled?: boolean;
  clientId?: string;
  clientSecret?: string;
  servicesId?: string;
  teamId?: string;
  keyId?: string;
  privateKey?: string;
}

export type EmailTemplateType = 'VERIFY_EMAIL' | 'PASSWORD_RESET' | 'VERIFY_AND_CHANGE_EMAIL' | 'RECOVER_EMAIL';

export interface EmailTemplate {
  type: EmailTemplateType;
  language: Locale;
  subject: string;
  /** HTML with %VARIABLES%. */
  body: string;
  /** False while the built-in default is in use. */
  customized: boolean;
}

export type SmtpTls = 'starttls' | 'tls' | 'none';

export interface SmtpSettings {
  host: string;
  port: number;
  username: string;
  passwordSet: boolean;
  tls: SmtpTls;
  senderName: string;
  senderAddress: string;
  replyTo: string;
  /** Email stays in the dev mailbox instead of going out over SMTP. */
  devMailbox: boolean;
}

/** `password: ""` removes the saved password. */
export type SmtpUpdate = Partial<Omit<SmtpSettings, 'passwordSet'>> & { password?: string };

export interface MailboxMessage {
  id: string;
  to: string;
  /** A template type, or TEST for a test message. */
  type: EmailTemplateType | 'TEST';
  language: Locale;
  subject: string;
  text: string;
  html: string;
  /** The action link the email carries; empty for a test message. */
  link: string;
  createTime: string;
}

export interface Mailbox {
  enabled: boolean;
  messages: MailboxMessage[];
}

// Realtime Database (/projects/{project}/database)

/** Any JSON value, as a database stores it. */
export type JsonValue = string | number | boolean | null | JsonValue[] | { [key: string]: JsonValue };

export interface DatabaseLimits {
  /** UTF-8 bytes of a key, and of a whole path. */
  keyBytes: number;
  pathBytes: number;
  /** Keys from the root: the path and the data written there counted together. */
  depth: number;
  stringBytes: number;
  /** The body of one console write. */
  writeBytes: number;
  exportBytes: number;
}

export interface DatabaseInfo {
  name: string;
  /** What config files carry: https://<project>-default-rtdb.<rtdb.domain>, or the development form. */
  databaseURL: string;
  /** False while the server runs without rtdb.enabled; the fields below are then absent. */
  enabled: boolean;
  devOpenRules?: boolean;
  writeCount?: number;
  size?: { rows: number; bytes: number; capped: boolean };
  limits?: DatabaseLimits;
}

/** A value stored at a leaf. */
export type LeafValue = string | number | boolean;

/** One child in a page: a leaf's value, or `hasChildren` for an object. */
export interface DataChild {
  key: string;
  value?: LeafValue;
  /** A string over 1000 bytes, cut; read the child's own path for all of it. */
  truncated?: boolean;
  hasChildren?: boolean;
}

/** One level of a node, as REST's shallow=true shows it. */
export interface DataPage {
  path: string;
  exists: boolean;
  /** The node itself when it is a leaf. */
  value?: LeafValue;
  children: DataChild[];
  nextPageToken: string;
}

/** The published rules; etag names this document for the publish that replaces it. */
export interface DatabaseRules {
  rules: string;
  etag: string;
}

/** A problem in a rules document, at its 1-based line and column. */
export interface RuleError {
  line: number;
  column: number;
  /** The rule it is in, such as rules/users/$uid/.write. */
  path?: string;
  message: string;
}
