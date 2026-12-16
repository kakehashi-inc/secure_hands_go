// Names for the API types of Documents/openapi.json (src/api/schema.d.ts).
import type { components } from './schema';

type Schemas = components['schemas'];

export type Me = Schemas['Me'];
export type MeUpdate = Schemas['MeUpdate'];
export type MyGroup = Schemas['MyGroup'];
export type MyGroupList = Schemas['MyGroupList'];
export type SystemConfig = Schemas['SystemConfig'];
export type SystemInfo = Schemas['SystemInfo'];
export type Timezones = Schemas['Timezones'];
export type LoginResult = Schemas['LoginResult'];
export type TotpSetup = Schemas['TotpSetup'];
export type RecoveryCodes = Schemas['RecoveryCodes'];
export type Session = Schemas['Session'];
export type SessionList = Schemas['SessionList'];
export type AdminUser = Schemas['AdminUser'];
export type AdminUserDetail = Schemas['AdminUserDetail'];
export type AdminUserPage = Schemas['AdminUserPage'];
export type UserCreate = Schemas['UserCreate'];
export type UserCreated = Schemas['UserCreated'];
export type UserUpdate = Schemas['UserUpdate'];
export type UserRef = Schemas['UserRef'];
export type GeneratedPassword = Schemas['GeneratedPassword'];
export type Group = Schemas['Group'];
export type GroupDetail = Schemas['GroupDetail'];
export type GroupPage = Schemas['GroupPage'];
export type GroupCreate = Schemas['GroupCreate'];
export type GroupLookup = Schemas['GroupLookup'];
export type GroupMember = Schemas['GroupMember'];
export type GroupMemberPage = Schemas['GroupMemberPage'];
export type GroupRef = Schemas['GroupRef'];
export type ApiKey = Schemas['ApiKey'];
export type ApiKeyCreate = Schemas['ApiKeyCreate'];
export type ApiKeyCreated = Schemas['ApiKeyCreated'];
export type ApiKeyPage = Schemas['ApiKeyPage'];
export type ApiKeyUpdate = Schemas['ApiKeyUpdate'];
export type Permission = Schemas['Permission'];
export type Scope = Schemas['Scope'];
export type Role = Schemas['Role'];
export type Theme = Schemas['Theme'];
export type ErrorCode = Schemas['ErrorCode'];
export type ErrorParams = Schemas['ErrorParams'];
export type ValidationError = Schemas['ValidationError'];
export type Quota = Schemas['Quota'];
export type UserLookup = Schemas['UserLookup'];
export type FileItem = Schemas['File'];
export type FilePage = Schemas['FilePage'];
export type FileType = Schemas['FileType'];
export type OwnerKind = Schemas['OwnerKind'];
export type FileUpdate = Schemas['FileUpdate'];
export type FileDuplicate = Schemas['FileDuplicate'];
export type FileReplace = Schemas['FileReplace'];
export type FileTransfer = Schemas['FileTransfer'];
export type RegenerateLinks = Schemas['RegenerateLinks'];
export type Hotlink = Schemas['Hotlink'];
export type BulkAction = Schemas['BulkAction'];
export type BulkResult = Schemas['BulkResult'];
export type ArchiveTicket = Schemas['ArchiveTicket'];
export type UploadCreate = Schemas['UploadCreate'];
export type UploadCreated = Schemas['UploadCreated'];
export type UploadSession = Schemas['UploadSession'];
export type UploadLastValues = Schemas['UploadLastValues'];
export type ListPreferences = Schemas['ListPreferences'];
export type ChipId = Schemas['ChipId'];
export type SavedFilter = Schemas['SavedFilter'];
export type SavedFilterList = Schemas['SavedFilterList'];
export type PublicShare = Schemas['PublicShare'];
export type PublicShareLocked = Schemas['PublicShareLocked'];
export type ShareUnlocked = Schemas['ShareUnlocked'];
export type ListWarning = Schemas['Warning'];
export type FileRequest = Schemas['FileRequest'];
export type FileRequestPage = Schemas['FileRequestPage'];
export type FileRequestCreate = Schemas['FileRequestCreate'];
export type FileRequestUpdate = Schemas['FileRequestUpdate'];
export type FileRequestStatus = Schemas['FileRequestStatus'];
export type FileRequestMembers = Schemas['FileRequestMembers'];
export type MemberUser = Schemas['MemberUser'];
export type MemberGroup = Schemas['MemberGroup'];
export type PublicRequest = Schemas['PublicRequest'];
export type PublicRequestLocked = Schemas['PublicRequestLocked'];
export type RequestUnlocked = Schemas['RequestUnlocked'];
export type PublicUploadCreate = Schemas['PublicUploadCreate'];
export type MyFile = Schemas['MyFile'];
export type MyFiles = Schemas['MyFiles'];
export type MyFileUpdate = Schemas['MyFileUpdate'];
export type UserE2EKey = Schemas['UserE2EKey'];
export type UserE2EKeyCreate = Schemas['UserE2EKeyCreate'];
export type UserE2EKeyUpdate = Schemas['UserE2EKeyUpdate'];
export type GroupE2EKey = Schemas['GroupE2EKey'];
export type GroupKeyring = Schemas['GroupKeyring'];
export type GroupKeyGeneration = Schemas['GroupKeyGeneration'];
export type GroupKeyMemberStatus = Schemas['GroupKeyMemberStatus'];
export type GroupKeyCreate = Schemas['GroupKeyCreate'];
export type GroupKeySharesInput = Schemas['GroupKeySharesInput'];
export type UserKeyShare = Schemas['UserKeyShare'];
export type GroupKeyShare = Schemas['GroupKeyShare'];
export type KeyShare = Schemas['KeyShare'];
export type KeySharesInput = Schemas['KeySharesInput'];
export type PendingShares = Schemas['PendingShares'];
export type KeyRecipient = Schemas['KeyRecipient'];
export type KeyRecipientList = Schemas['KeyRecipientList'];
export type RequestE2EKeyInput = Schemas['RequestE2EKeyInput'];
export type RequestKeyRotate = Schemas['RequestKeyRotate'];
export type RequestKeyWrapList = Schemas['RequestKeyWrapList'];
export type DetachedRequestKeyList = Schemas['DetachedRequestKeyList'];
export type E2EEnvelope = Schemas['E2EEnvelope'];
export type E2EIndex = Schemas['E2EIndex'];
export type E2EIndexEntry = Schemas['E2EIndexEntry'];
export type E2EStatus = Schemas['E2EStatus'];
export type UploadE2E = Schemas['UploadE2E'];
export type Settings = Schemas['Settings'];
export type SettingsPatch = Schemas['SettingsPatch'];
export type SettingsImpacts = Schemas['SettingsImpacts'];
export type SettingsSchema = Schemas['SettingsSchema'];
export type SettingDefinition = Schemas['SettingDefinition'];
export type SettingCategory = SettingDefinition['category'];
export type MailTest = Schemas['MailTest'];
export type MailTestResult = Schemas['MailTestResult'];
export type SystemStatus = Schemas['SystemStatus'];
export type StatsBucket = Schemas['StatsBucket'];
export type StatsTotals = Schemas['StatsTotals'];
export type StorageBackend = Schemas['StorageBackend'];
export type StorageBackends = Schemas['StorageBackends'];
export type StorageTarget = Schemas['StorageTarget'];
export type StorageUpdate = Schemas['StorageUpdate'];
export type StorageOptions = Schemas['StorageOptions'];
export type StorageTestResult = Schemas['StorageTestResult'];
export type AuditLogEntry = Schemas['AuditLogEntry'];
export type AuditLogPage = Schemas['AuditLogPage'];
export type AccessLogEntry = Schemas['AccessLogEntry'];
export type AccessLogPage = Schemas['AccessLogPage'];
export type LogPurgeResult = Schemas['LogPurgeResult'];
export type PrivacyRequest = Schemas['PrivacyRequest'];
export type PrivacyResult = Schemas['PrivacyResult'];
export type PasswordResetAvailability = Schemas['PasswordResetAvailability'];
export type PasswordResetCheck = Schemas['PasswordResetCheck'];
export type PasswordResetComplete = Schemas['PasswordResetComplete'];
export type EmailChangePending = Schemas['EmailChangePending'];

/** The seven permissions, in the order of the API. */
export const PERMISSIONS: readonly Permission[] = [
    'shared.view',
    'shared.manage',
    'others.view',
    'others.manage',
    'requests.create',
    'api_keys.create',
    'logs.view',
];

/** The fifteen API key scopes, in the order of the API. */
export const SCOPES: readonly Scope[] = [
    'files:read',
    'files:write',
    'files:delete',
    'requests:read',
    'requests:write',
    'api_keys:read',
    'api_keys:write',
    'me:read',
    'me:write',
    'logs:read',
    'logs:write',
    'users:read',
    'users:write',
    'settings:read',
    'settings:write',
];
