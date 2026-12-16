export namespace main {
	
	export class UpdateStatus {
	    available: boolean;
	    version: string;
	
	    static createFrom(source: any = {}) {
	        return new UpdateStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.available = source["available"];
	        this.version = source["version"];
	    }
	}
	export class AboutInfo {
	    installed: boolean;
	    version: string;
	    commit: string;
	    channel: string;
	    released: string;
	    update: UpdateStatus;
	
	    static createFrom(source: any = {}) {
	        return new AboutInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.installed = source["installed"];
	        this.version = source["version"];
	        this.commit = source["commit"];
	        this.channel = source["channel"];
	        this.released = source["released"];
	        this.update = this.convertValues(source["update"], UpdateStatus);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class AccountFile {
	    name: string;
	    kind: string;
	    size: number;
	    from?: string;
	    note?: string;
	    preview?: string;
	
	    static createFrom(source: any = {}) {
	        return new AccountFile(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.kind = source["kind"];
	        this.size = source["size"];
	        this.from = source["from"];
	        this.note = source["note"];
	        this.preview = source["preview"];
	    }
	}
	export class AccountSummary {
	    slug: string;
	    username: string;
	    has_avatar: boolean;
	
	    static createFrom(source: any = {}) {
	        return new AccountSummary(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.slug = source["slug"];
	        this.username = source["username"];
	        this.has_avatar = source["has_avatar"];
	    }
	}
	export class AccountView {
	    username: string;
	    fingerprint: string;
	    has_avatar: boolean;
	    imported_settings?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new AccountView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.username = source["username"];
	        this.fingerprint = source["fingerprint"];
	        this.has_avatar = source["has_avatar"];
	        this.imported_settings = source["imported_settings"];
	    }
	}
	export class Attachment {
	    url: string;
	    name: string;
	    mime: string;
	    spoiler?: boolean;
	    missing?: boolean;
	    width?: number;
	    height?: number;
	
	    static createFrom(source: any = {}) {
	        return new Attachment(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.url = source["url"];
	        this.name = source["name"];
	        this.mime = source["mime"];
	        this.spoiler = source["spoiler"];
	        this.missing = source["missing"];
	        this.width = source["width"];
	        this.height = source["height"];
	    }
	}
	export class AudioDevice {
	    id: string;
	    label: string;
	    default: boolean;
	
	    static createFrom(source: any = {}) {
	        return new AudioDevice(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.label = source["label"];
	        this.default = source["default"];
	    }
	}
	export class AudioDeviceList {
	    supported: boolean;
	    server: string;
	    inputs: AudioDevice[];
	    outputs: AudioDevice[];
	
	    static createFrom(source: any = {}) {
	        return new AudioDeviceList(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.supported = source["supported"];
	        this.server = source["server"];
	        this.inputs = this.convertValues(source["inputs"], AudioDevice);
	        this.outputs = this.convertValues(source["outputs"], AudioDevice);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class Board {
	    id: string;
	    room_id: string;
	    name: string;
	    is_private: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Board(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.room_id = source["room_id"];
	        this.name = source["name"];
	        this.is_private = source["is_private"];
	    }
	}
	export class BotCert {
	    v: number;
	    bot_key: string;
	    name: string;
	    description: string;
	    maker_key: string;
	    created: number;
	    sig: string;
	
	    static createFrom(source: any = {}) {
	        return new BotCert(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.v = source["v"];
	        this.bot_key = source["bot_key"];
	        this.name = source["name"];
	        this.description = source["description"];
	        this.maker_key = source["maker_key"];
	        this.created = source["created"];
	        this.sig = source["sig"];
	    }
	}
	export class BotLinkInfo {
	    cert: BotCert;
	    permissions: number;
	    fingerprint: string;
	    maker_fingerprint: string;
	    maker_here: string;
	    maker_name: string;
	    maker_check: string;
	    maker_note: string;
	    mine: boolean;
	
	    static createFrom(source: any = {}) {
	        return new BotLinkInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.cert = this.convertValues(source["cert"], BotCert);
	        this.permissions = source["permissions"];
	        this.fingerprint = source["fingerprint"];
	        this.maker_fingerprint = source["maker_fingerprint"];
	        this.maker_here = source["maker_here"];
	        this.maker_name = source["maker_name"];
	        this.maker_check = source["maker_check"];
	        this.maker_note = source["maker_note"];
	        this.mine = source["mine"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class CameraDevice {
	    id: string;
	    name: string;
	
	    static createFrom(source: any = {}) {
	        return new CameraDevice(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	    }
	}
	export class CameraMode {
	    w: number;
	    h: number;
	    fps: number;
	    format: string;
	
	    static createFrom(source: any = {}) {
	        return new CameraMode(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.w = source["w"];
	        this.h = source["h"];
	        this.fps = source["fps"];
	        this.format = source["format"];
	    }
	}
	export class CameraStart {
	    id: string;
	    w: number;
	    h: number;
	    fps: number;
	    modeFps: number;
	    format: string;
	    send: boolean;
	    preview: boolean;
	    encoder: string;
	
	    static createFrom(source: any = {}) {
	        return new CameraStart(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.w = source["w"];
	        this.h = source["h"];
	        this.fps = source["fps"];
	        this.modeFps = source["modeFps"];
	        this.format = source["format"];
	        this.send = source["send"];
	        this.preview = source["preview"];
	        this.encoder = source["encoder"];
	    }
	}
	export class LinkPreview {
	    url: string;
	    title?: string;
	    description?: string;
	    image?: string;
	    site_name?: string;
	    kind?: string;
	    video?: string;
	
	    static createFrom(source: any = {}) {
	        return new LinkPreview(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.url = source["url"];
	        this.title = source["title"];
	        this.description = source["description"];
	        this.image = source["image"];
	        this.site_name = source["site_name"];
	        this.kind = source["kind"];
	        this.video = source["video"];
	    }
	}
	export class ReplyPreview {
	    id: string;
	    username: string;
	    content: string;
	    attachments: number;
	    deleted: boolean;
	    imported_from?: string;
	
	    static createFrom(source: any = {}) {
	        return new ReplyPreview(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.username = source["username"];
	        this.content = source["content"];
	        this.attachments = source["attachments"];
	        this.deleted = source["deleted"];
	        this.imported_from = source["imported_from"];
	    }
	}
	export class Reaction {
	    emoji: string;
	    count: number;
	    users: string[];
	    imported?: number;
	
	    static createFrom(source: any = {}) {
	        return new Reaction(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.emoji = source["emoji"];
	        this.count = source["count"];
	        this.users = source["users"];
	        this.imported = source["imported"];
	    }
	}
	export class ChatMessage {
	    id: string;
	    board_id: string;
	    username: string;
	    content: string;
	    attachments: Attachment[];
	    edited: boolean;
	    created_at: string;
	    pinned: boolean;
	    reactions: Reaction[];
	    reply_to?: string;
	    reply?: ReplyPreview;
	    kind?: string;
	    imported_from?: string;
	    e2ee?: string;
	    imported_name?: string;
	    preview?: LinkPreview;
	    author_kind?: string;
	    unverified?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ChatMessage(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.board_id = source["board_id"];
	        this.username = source["username"];
	        this.content = source["content"];
	        this.attachments = this.convertValues(source["attachments"], Attachment);
	        this.edited = source["edited"];
	        this.created_at = source["created_at"];
	        this.pinned = source["pinned"];
	        this.reactions = this.convertValues(source["reactions"], Reaction);
	        this.reply_to = source["reply_to"];
	        this.reply = this.convertValues(source["reply"], ReplyPreview);
	        this.kind = source["kind"];
	        this.imported_from = source["imported_from"];
	        this.e2ee = source["e2ee"];
	        this.imported_name = source["imported_name"];
	        this.preview = this.convertValues(source["preview"], LinkPreview);
	        this.author_kind = source["author_kind"];
	        this.unverified = source["unverified"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ClipboardFiles {
	    paths: string[];
	    mime: string;
	    data: string;
	
	    static createFrom(source: any = {}) {
	        return new ClipboardFiles(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.paths = source["paths"];
	        this.mime = source["mime"];
	        this.data = source["data"];
	    }
	}
	export class CloudDevice {
	    id: number;
	    name: string;
	    added_at: number;
	    last_seen: number;
	
	    static createFrom(source: any = {}) {
	        return new CloudDevice(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.added_at = source["added_at"];
	        this.last_seen = source["last_seen"];
	    }
	}
	export class CloudRecoverResult {
	    account?: AccountView;
	    recovery_key: string;
	
	    static createFrom(source: any = {}) {
	        return new CloudRecoverResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.account = this.convertValues(source["account"], AccountView);
	        this.recovery_key = source["recovery_key"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class CloudStatusView {
	    online: boolean;
	    server: string;
	    username: string;
	    email: string;
	    email_verified: boolean;
	    verify_by: number;
	    last_sync: number;
	    vault_size: number;
	    syncing: boolean;
	    error: string;
	    gone: boolean;
	    log_seq: number;
	    log_problem: string;
	    local_username: string;
	
	    static createFrom(source: any = {}) {
	        return new CloudStatusView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.online = source["online"];
	        this.server = source["server"];
	        this.username = source["username"];
	        this.email = source["email"];
	        this.email_verified = source["email_verified"];
	        this.verify_by = source["verify_by"];
	        this.last_sync = source["last_sync"];
	        this.vault_size = source["vault_size"];
	        this.syncing = source["syncing"];
	        this.error = source["error"];
	        this.gone = source["gone"];
	        this.log_seq = source["log_seq"];
	        this.log_problem = source["log_problem"];
	        this.local_username = source["local_username"];
	    }
	}
	export class ConnectionSecurity {
	    https: boolean;
	    tls_version?: string;
	    issuer?: string;
	    subject?: string;
	    expires_at?: string;
	
	    static createFrom(source: any = {}) {
	        return new ConnectionSecurity(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.https = source["https"];
	        this.tls_version = source["tls_version"];
	        this.issuer = source["issuer"];
	        this.subject = source["subject"];
	        this.expires_at = source["expires_at"];
	    }
	}
	export class CustomEmoji {
	    id: string;
	    name: string;
	    animated: boolean;
	    hidden: boolean;
	    created_by: string;
	
	    static createFrom(source: any = {}) {
	        return new CustomEmoji(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.animated = source["animated"];
	        this.hidden = source["hidden"];
	        this.created_by = source["created_by"];
	    }
	}
	export class CustomGame {
	    path: string;
	    name: string;
	    hidden?: boolean;
	    icon?: string;
	
	    static createFrom(source: any = {}) {
	        return new CustomGame(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.name = source["name"];
	        this.hidden = source["hidden"];
	        this.icon = source["icon"];
	    }
	}
	export class CustomStatus {
	    text: string;
	    emoji: string;
	    expires: string;
	    set_at?: string;
	
	    static createFrom(source: any = {}) {
	        return new CustomStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.text = source["text"];
	        this.emoji = source["emoji"];
	        this.expires = source["expires"];
	        this.set_at = source["set_at"];
	    }
	}
	export class Download {
	    id: string;
	    name: string;
	    path: string;
	    state: string;
	    done: number;
	    total: number;
	    speed: number;
	    error?: string;
	    started: number;
	    finished?: number;
	    risky?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Download(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.path = source["path"];
	        this.state = source["state"];
	        this.done = source["done"];
	        this.total = source["total"];
	        this.speed = source["speed"];
	        this.error = source["error"];
	        this.started = source["started"];
	        this.finished = source["finished"];
	        this.risky = source["risky"];
	    }
	}
	export class DownloadSettings {
	    ask: boolean;
	    folder: string;
	    is_default: boolean;
	
	    static createFrom(source: any = {}) {
	        return new DownloadSettings(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ask = source["ask"];
	        this.folder = source["folder"];
	        this.is_default = source["is_default"];
	    }
	}
	export class DownloadSource {
	    kind: string;
	    url?: string;
	    name: string;
	    message_id?: string;
	
	    static createFrom(source: any = {}) {
	        return new DownloadSource(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.kind = source["kind"];
	        this.url = source["url"];
	        this.name = source["name"];
	        this.message_id = source["message_id"];
	    }
	}
	export class EmojiFile {
	    path: string;
	    file: string;
	    name: string;
	    size: number;
	    preview: string;
	
	    static createFrom(source: any = {}) {
	        return new EmojiFile(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.file = source["file"];
	        this.name = source["name"];
	        this.size = source["size"];
	        this.preview = source["preview"];
	    }
	}
	export class EncoderChoice {
	    id: string;
	    label: string;
	    available: boolean;
	    reason: string;
	
	    static createFrom(source: any = {}) {
	        return new EncoderChoice(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.label = source["label"];
	        this.available = source["available"];
	        this.reason = source["reason"];
	    }
	}
	export class GameActivitySetting {
	    supported: boolean;
	    enabled: boolean;
	    current: string;
	
	    static createFrom(source: any = {}) {
	        return new GameActivitySetting(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.supported = source["supported"];
	        this.enabled = source["enabled"];
	        this.current = source["current"];
	    }
	}
	export class ImportedProfile {
	    source: string;
	    name: string;
	    handle: string;
	    first_message: string;
	    requested: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ImportedProfile(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.source = source["source"];
	        this.name = source["name"];
	        this.handle = source["handle"];
	        this.first_message = source["first_message"];
	        this.requested = source["requested"];
	    }
	}
	export class InviteInfo {
	    code: string;
	    expires_at: string;
	    minutes: number;
	
	    static createFrom(source: any = {}) {
	        return new InviteInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.code = source["code"];
	        this.expires_at = source["expires_at"];
	        this.minutes = source["minutes"];
	    }
	}
	export class KeybindSpec {
	    id: string;
	    action: string;
	    key: string;
	    mods: string[];
	
	    static createFrom(source: any = {}) {
	        return new KeybindSpec(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.action = source["action"];
	        this.key = source["key"];
	        this.mods = source["mods"];
	    }
	}
	export class KeybindSupport {
	    global: boolean;
	    mouse: boolean;
	    reason: string;
	
	    static createFrom(source: any = {}) {
	        return new KeybindSupport(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.global = source["global"];
	        this.mouse = source["mouse"];
	        this.reason = source["reason"];
	    }
	}
	
	export class MediaSupport {
	    ok: boolean;
	    convert: boolean;
	    missing: string[];
	    install: string;
	    h264: boolean;
	    h264Install: string;
	
	    static createFrom(source: any = {}) {
	        return new MediaSupport(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ok = source["ok"];
	        this.convert = source["convert"];
	        this.missing = source["missing"];
	        this.install = source["install"];
	        this.h264 = source["h264"];
	        this.h264Install = source["h264Install"];
	    }
	}
	export class MemberIdentityView {
	    known: boolean;
	    self: boolean;
	    fingerprint: string;
	    directory: string;
	    name: string;
	    note: string;
	    problem: string;
	    changed: boolean;
	
	    static createFrom(source: any = {}) {
	        return new MemberIdentityView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.known = source["known"];
	        this.self = source["self"];
	        this.fingerprint = source["fingerprint"];
	        this.directory = source["directory"];
	        this.name = source["name"];
	        this.note = source["note"];
	        this.problem = source["problem"];
	        this.changed = source["changed"];
	    }
	}
	export class MessageZip {
	    url: string;
	    name: string;
	    size: number;
	
	    static createFrom(source: any = {}) {
	        return new MessageZip(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.url = source["url"];
	        this.name = source["name"];
	        this.size = source["size"];
	    }
	}
	export class MyBot {
	    cert: BotCert;
	    permissions: number;
	    revoked_at?: number;
	    add_link?: string;
	    fingerprint?: string;
	
	    static createFrom(source: any = {}) {
	        return new MyBot(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.cert = this.convertValues(source["cert"], BotCert);
	        this.permissions = source["permissions"];
	        this.revoked_at = source["revoked_at"];
	        this.add_link = source["add_link"];
	        this.fingerprint = source["fingerprint"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class NewBotResult {
	    bot: MyBot;
	    token: string;
	
	    static createFrom(source: any = {}) {
	        return new NewBotResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.bot = this.convertValues(source["bot"], MyBot);
	        this.token = source["token"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class OutboxFile {
	    path: string;
	    name: string;
	    size: number;
	    mtime: number;
	    spoiler?: boolean;
	    convert?: boolean;
	    stashed?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new OutboxFile(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.name = source["name"];
	        this.size = source["size"];
	        this.mtime = source["mtime"];
	        this.spoiler = source["spoiler"];
	        this.convert = source["convert"];
	        this.stashed = source["stashed"];
	    }
	}
	export class OutboxEntry {
	    id: string;
	    board: string;
	    content: string;
	    display?: string;
	    replyTo?: string;
	    files: OutboxFile[];
	    created: number;
	
	    static createFrom(source: any = {}) {
	        return new OutboxEntry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.board = source["board"];
	        this.content = source["content"];
	        this.display = source["display"];
	        this.replyTo = source["replyTo"];
	        this.files = this.convertValues(source["files"], OutboxFile);
	        this.created = source["created"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	export class OutboxFileInfo {
	    status: string;
	    size: number;
	    mtime: number;
	
	    static createFrom(source: any = {}) {
	        return new OutboxFileInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.status = source["status"];
	        this.size = source["size"];
	        this.mtime = source["mtime"];
	    }
	}
	export class OwnProfile {
	    nickname: string;
	    bio: string;
	    banner: string;
	    tint: string;
	
	    static createFrom(source: any = {}) {
	        return new OwnProfile(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.nickname = source["nickname"];
	        this.bio = source["bio"];
	        this.banner = source["banner"];
	        this.tint = source["tint"];
	    }
	}
	export class PlayerInfo {
	    id: string;
	    duration: number;
	    width: number;
	    height: number;
	    hasVideo: boolean;
	    hasAudio: boolean;
	
	    static createFrom(source: any = {}) {
	        return new PlayerInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.duration = source["duration"];
	        this.width = source["width"];
	        this.height = source["height"];
	        this.hasVideo = source["hasVideo"];
	        this.hasAudio = source["hasAudio"];
	    }
	}
	
	export class RendererInfo {
	    supported: boolean;
	    mode: string;
	    running: string;
	    active: string;
	    reason: string;
	    envSet: string;
	    gpus: string;
	    webkit: string;
	    legacyAvailable: boolean;
	
	    static createFrom(source: any = {}) {
	        return new RendererInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.supported = source["supported"];
	        this.mode = source["mode"];
	        this.running = source["running"];
	        this.active = source["active"];
	        this.reason = source["reason"];
	        this.envSet = source["envSet"];
	        this.gpus = source["gpus"];
	        this.webkit = source["webkit"];
	        this.legacyAvailable = source["legacyAvailable"];
	    }
	}
	
	export class RevokeResult {
	    dropped: string[];
	    told: number;
	    failed: string[];
	
	    static createFrom(source: any = {}) {
	        return new RevokeResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.dropped = source["dropped"];
	        this.told = source["told"];
	        this.failed = source["failed"];
	    }
	}
	export class Room {
	    id: string;
	    name: string;
	    is_private: boolean;
	    room_type: string;
	
	    static createFrom(source: any = {}) {
	        return new Room(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.is_private = source["is_private"];
	        this.room_type = source["room_type"];
	    }
	}
	export class RosterAccess {
	    board: string;
	    all?: boolean;
	    readers?: string[];
	
	    static createFrom(source: any = {}) {
	        return new RosterAccess(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.board = source["board"];
	        this.all = source["all"];
	        this.readers = source["readers"];
	    }
	}
	export class RosterMember {
	    key: string;
	    kind: string;
	    name?: string;
	
	    static createFrom(source: any = {}) {
	        return new RosterMember(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.key = source["key"];
	        this.kind = source["kind"];
	        this.name = source["name"];
	    }
	}
	export class RosterPolicy {
	    approvers: string;
	    need: string;
	    n?: number;
	
	    static createFrom(source: any = {}) {
	        return new RosterPolicy(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.approvers = source["approvers"];
	        this.need = source["need"];
	        this.n = source["n"];
	    }
	}
	export class RosterStartReq {
	    policy: RosterPolicy;
	    members: RosterMember[];
	    managers: string[];
	    access: RosterAccess[];
	
	    static createFrom(source: any = {}) {
	        return new RosterStartReq(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.policy = this.convertValues(source["policy"], RosterPolicy);
	        this.members = this.convertValues(source["members"], RosterMember);
	        this.managers = source["managers"];
	        this.access = this.convertValues(source["access"], RosterAccess);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class RunningProgram {
	    path: string;
	    name: string;
	    title: string;
	    detected: string;
	    icon: string;
	
	    static createFrom(source: any = {}) {
	        return new RunningProgram(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.name = source["name"];
	        this.title = source["title"];
	        this.detected = source["detected"];
	        this.icon = source["icon"];
	    }
	}
	export class DepartedMember {
	    username: string;
	    fingerprint: string;
	    how: string;
	    left_at: string;
	
	    static createFrom(source: any = {}) {
	        return new DepartedMember(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.username = source["username"];
	        this.fingerprint = source["fingerprint"];
	        this.how = source["how"];
	        this.left_at = source["left_at"];
	    }
	}
	export class SavedServer {
	    domain: string;
	    server_key: string;
	    display_name: string;
	    last_username: string;
	    custom_name?: string;
	
	    static createFrom(source: any = {}) {
	        return new SavedServer(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.domain = source["domain"];
	        this.server_key = source["server_key"];
	        this.display_name = source["display_name"];
	        this.last_username = source["last_username"];
	        this.custom_name = source["custom_name"];
	    }
	}
	export class ScreenStart {
	    id: string;
	    height: number;
	    fps: number;
	    encoder: string;
	    preview: boolean;
	    audio: boolean;
	    hideBorder: boolean;
	    title: string;
	
	    static createFrom(source: any = {}) {
	        return new ScreenStart(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.height = source["height"];
	        this.fps = source["fps"];
	        this.encoder = source["encoder"];
	        this.preview = source["preview"];
	        this.audio = source["audio"];
	        this.hideBorder = source["hideBorder"];
	        this.title = source["title"];
	    }
	}
	export class SearchAuthor {
	    username: string;
	    messages: number;
	    last_at: string;
	    imported: boolean;
	    member: boolean;
	
	    static createFrom(source: any = {}) {
	        return new SearchAuthor(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.username = source["username"];
	        this.messages = source["messages"];
	        this.last_at = source["last_at"];
	        this.imported = source["imported"];
	        this.member = source["member"];
	    }
	}
	export class SearchCopyInfo {
	    server: string;
	    available: boolean;
	    enabled: boolean;
	    messages: number;
	    bytes: number;
	    oldest_at: string;
	    complete: boolean;
	    downloading: boolean;
	    total: number;
	
	    static createFrom(source: any = {}) {
	        return new SearchCopyInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.server = source["server"];
	        this.available = source["available"];
	        this.enabled = source["enabled"];
	        this.messages = source["messages"];
	        this.bytes = source["bytes"];
	        this.oldest_at = source["oldest_at"];
	        this.complete = source["complete"];
	        this.downloading = source["downloading"];
	        this.total = source["total"];
	    }
	}
	export class SearchResult {
	    id: string;
	    board_id: string;
	    username: string;
	    content: string;
	    attachments: Attachment[];
	    edited: boolean;
	    created_at: string;
	    pinned: boolean;
	    reactions: Reaction[];
	    reply_to?: string;
	    reply?: ReplyPreview;
	    kind?: string;
	    imported_from?: string;
	    e2ee?: string;
	    imported_name?: string;
	    preview?: LinkPreview;
	    author_kind?: string;
	    unverified?: boolean;
	    board_name: string;
	    room_id: string;
	
	    static createFrom(source: any = {}) {
	        return new SearchResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.board_id = source["board_id"];
	        this.username = source["username"];
	        this.content = source["content"];
	        this.attachments = this.convertValues(source["attachments"], Attachment);
	        this.edited = source["edited"];
	        this.created_at = source["created_at"];
	        this.pinned = source["pinned"];
	        this.reactions = this.convertValues(source["reactions"], Reaction);
	        this.reply_to = source["reply_to"];
	        this.reply = this.convertValues(source["reply"], ReplyPreview);
	        this.kind = source["kind"];
	        this.imported_from = source["imported_from"];
	        this.e2ee = source["e2ee"];
	        this.imported_name = source["imported_name"];
	        this.preview = this.convertValues(source["preview"], LinkPreview);
	        this.author_kind = source["author_kind"];
	        this.unverified = source["unverified"];
	        this.board_name = source["board_name"];
	        this.room_id = source["room_id"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class SearchPage {
	    results: SearchResult[];
	    next: string;
	    searched: number;
	    total: number;
	    oldest_at: string;
	    copy: boolean;
	
	    static createFrom(source: any = {}) {
	        return new SearchPage(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.results = this.convertValues(source["results"], SearchResult);
	        this.next = source["next"];
	        this.searched = source["searched"];
	        this.total = source["total"];
	        this.oldest_at = source["oldest_at"];
	        this.copy = source["copy"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	export class ServerBuild {
	    name: string;
	    version: string;
	    commit: string;
	    commit_date: string;
	    modified: boolean;
	    repository: string;
	
	    static createFrom(source: any = {}) {
	        return new ServerBuild(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.version = source["version"];
	        this.commit = source["commit"];
	        this.commit_date = source["commit_date"];
	        this.modified = source["modified"];
	        this.repository = source["repository"];
	    }
	}
	export class ServerBuildCheck {
	    status: string;
	    behind: number;
	    days_behind: number;
	    latest_commit: string;
	    latest_date: string;
	
	    static createFrom(source: any = {}) {
	        return new ServerBuildCheck(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.status = source["status"];
	        this.behind = source["behind"];
	        this.days_behind = source["days_behind"];
	        this.latest_commit = source["latest_commit"];
	        this.latest_date = source["latest_date"];
	    }
	}
	export class ServerTheme {
	    base: string;
	    accent: string;
	    blur: number;
	    dim: number;
	    bg_updated_at: number;
	
	    static createFrom(source: any = {}) {
	        return new ServerTheme(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.base = source["base"];
	        this.accent = source["accent"];
	        this.blur = source["blur"];
	        this.dim = source["dim"];
	        this.bg_updated_at = source["bg_updated_at"];
	    }
	}
	export class ServerInfo {
	    name: string;
	    requires_key: boolean;
	    description: string;
	    banner_updated_at: number;
	    icon_updated_at: number;
	    theme?: ServerTheme;
	    owner: string;
	    max_upload_mb?: number;
	    pq_sigs: boolean;
	    require_join_v2: boolean;
	    build?: ServerBuild;
	
	    static createFrom(source: any = {}) {
	        return new ServerInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.requires_key = source["requires_key"];
	        this.description = source["description"];
	        this.banner_updated_at = source["banner_updated_at"];
	        this.icon_updated_at = source["icon_updated_at"];
	        this.theme = this.convertValues(source["theme"], ServerTheme);
	        this.owner = source["owner"];
	        this.max_upload_mb = source["max_upload_mb"];
	        this.pq_sigs = source["pq_sigs"];
	        this.require_join_v2 = source["require_join_v2"];
	        this.build = this.convertValues(source["build"], ServerBuild);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	export class ShareSource {
	    id: string;
	    kind: string;
	    name: string;
	    app: string;
	    w: number;
	    h: number;
	    primary: boolean;
	    index: number;
	    thumb: string;
	    note: string;
	
	    static createFrom(source: any = {}) {
	        return new ShareSource(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.kind = source["kind"];
	        this.name = source["name"];
	        this.app = source["app"];
	        this.w = source["w"];
	        this.h = source["h"];
	        this.primary = source["primary"];
	        this.index = source["index"];
	        this.thumb = source["thumb"];
	        this.note = source["note"];
	    }
	}
	export class StartupSetting {
	    supported: boolean;
	    enabled: boolean;
	
	    static createFrom(source: any = {}) {
	        return new StartupSetting(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.supported = source["supported"];
	        this.enabled = source["enabled"];
	    }
	}
	export class Sticker {
	    id: string;
	    name: string;
	    description: string;
	    animated: boolean;
	    hidden: boolean;
	    created_by: string;
	
	    static createFrom(source: any = {}) {
	        return new Sticker(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.description = source["description"];
	        this.animated = source["animated"];
	        this.hidden = source["hidden"];
	        this.created_by = source["created_by"];
	    }
	}
	
	export class UploadResult {
	    url: string;
	    filename: string;
	    mime: string;
	
	    static createFrom(source: any = {}) {
	        return new UploadResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.url = source["url"];
	        this.filename = source["filename"];
	        this.mime = source["mime"];
	    }
	}
	export class UsagePart {
	    name: string;
	    processes: number;
	    memory: number;
	
	    static createFrom(source: any = {}) {
	        return new UsagePart(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.processes = source["processes"];
	        this.memory = source["memory"];
	    }
	}
	export class Usage {
	    supported: boolean;
	    memory: number;
	    cpu?: number;
	    gpu?: number;
	    parts: UsagePart[];
	    processes: number;
	
	    static createFrom(source: any = {}) {
	        return new Usage(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.supported = source["supported"];
	        this.memory = source["memory"];
	        this.cpu = source["cpu"];
	        this.gpu = source["gpu"];
	        this.parts = this.convertValues(source["parts"], UsagePart);
	        this.processes = source["processes"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	export class UserProfile {
	    username: string;
	    nickname: string;
	    global_nickname: string;
	    bio: string;
	    tint: string;
	    banner: string;
	    member_since: string;
	    imported?: ImportedProfile;
	
	    static createFrom(source: any = {}) {
	        return new UserProfile(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.username = source["username"];
	        this.nickname = source["nickname"];
	        this.global_nickname = source["global_nickname"];
	        this.bio = source["bio"];
	        this.tint = source["tint"];
	        this.banner = source["banner"];
	        this.member_since = source["member_since"];
	        this.imported = this.convertValues(source["imported"], ImportedProfile);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class WindowSettings {
	    supported: boolean;
	    minimize_to_tray: boolean;
	    start_minimized: boolean;
	
	    static createFrom(source: any = {}) {
	        return new WindowSettings(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.supported = source["supported"];
	        this.minimize_to_tray = source["minimize_to_tray"];
	        this.start_minimized = source["start_minimized"];
	    }
	}
	export class e2eePeerState {
	    user: string;
	    status: string;
	
	    static createFrom(source: any = {}) {
	        return new e2eePeerState(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.user = source["user"];
	        this.status = source["status"];
	    }
	}
	export class e2eeState {
	    active: boolean;
	    code: string;
	    peers: e2eePeerState[];
	
	    static createFrom(source: any = {}) {
	        return new e2eeState(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.active = source["active"];
	        this.code = source["code"];
	        this.peers = this.convertValues(source["peers"], e2eePeerState);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class rosterAccessInfo {
	    board: string;
	    all: boolean;
	    readers: string[];
	
	    static createFrom(source: any = {}) {
	        return new rosterAccessInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.board = source["board"];
	        this.all = source["all"];
	        this.readers = source["readers"];
	    }
	}
	export class rosterChangeInfo {
	    op: number[];
	    signers: string[];
	
	    static createFrom(source: any = {}) {
	        return new rosterChangeInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.op = source["op"];
	        this.signers = source["signers"];
	    }
	}
	export class rosterProposalInfo {
	    id: string;
	    op: number[];
	    by: string;
	    signers: string[];
	    approvals: number;
	    needed: number;
	    ready: boolean;
	    problem: string;
	    mine: boolean;
	    signed: boolean;
	    rejecters: string[];
	    rejected: boolean;
	    turned_down: boolean;
	    created_at: string;
	
	    static createFrom(source: any = {}) {
	        return new rosterProposalInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.op = source["op"];
	        this.by = source["by"];
	        this.signers = source["signers"];
	        this.approvals = source["approvals"];
	        this.needed = source["needed"];
	        this.ready = source["ready"];
	        this.problem = source["problem"];
	        this.mine = source["mine"];
	        this.signed = source["signed"];
	        this.rejecters = source["rejecters"];
	        this.rejected = source["rejected"];
	        this.turned_down = source["turned_down"];
	        this.created_at = source["created_at"];
	    }
	}
	export class rosterMemberInfo {
	    key: string;
	    name: string;
	    kind: string;
	    manager: boolean;
	    owner: boolean;
	    boards: string[];
	
	    static createFrom(source: any = {}) {
	        return new rosterMemberInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.key = source["key"];
	        this.name = source["name"];
	        this.kind = source["kind"];
	        this.manager = source["manager"];
	        this.owner = source["owner"];
	        this.boards = source["boards"];
	    }
	}
	export class rosterInfo {
	    state: string;
	    problem: string;
	    id: string;
	    head: string;
	    owner: string;
	    policy: RosterPolicy;
	    approvers: string[];
	    needed: number;
	    me: string;
	    members: rosterMemberInfo[];
	    access: rosterAccessInfo[];
	    proposals: rosterProposalInfo[];
	    changes: rosterChangeInfo[];
	    rejected: number;
	    rejected_why: string[];
	    forks: string[];
	    strict: boolean;
	    pending_join: boolean;
	
	    static createFrom(source: any = {}) {
	        return new rosterInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.state = source["state"];
	        this.problem = source["problem"];
	        this.id = source["id"];
	        this.head = source["head"];
	        this.owner = source["owner"];
	        this.policy = this.convertValues(source["policy"], RosterPolicy);
	        this.approvers = source["approvers"];
	        this.needed = source["needed"];
	        this.me = source["me"];
	        this.members = this.convertValues(source["members"], rosterMemberInfo);
	        this.access = this.convertValues(source["access"], rosterAccessInfo);
	        this.proposals = this.convertValues(source["proposals"], rosterProposalInfo);
	        this.changes = this.convertValues(source["changes"], rosterChangeInfo);
	        this.rejected = source["rejected"];
	        this.rejected_why = source["rejected_why"];
	        this.forks = source["forks"];
	        this.strict = source["strict"];
	        this.pending_join = source["pending_join"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	
	export class rosterServerMember {
	    key: string;
	    username: string;
	    kind: string;
	
	    static createFrom(source: any = {}) {
	        return new rosterServerMember(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.key = source["key"];
	        this.username = source["username"];
	        this.kind = source["kind"];
	    }
	}
	export class rosterServerView {
	    members: rosterServerMember[];
	    bots: string[];
	    bots_ok: boolean;
	    boards: Record<string, Array<string>>;
	
	    static createFrom(source: any = {}) {
	        return new rosterServerView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.members = this.convertValues(source["members"], rosterServerMember);
	        this.bots = source["bots"];
	        this.bots_ok = source["bots_ok"];
	        this.boards = source["boards"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

