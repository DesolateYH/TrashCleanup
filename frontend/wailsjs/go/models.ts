export namespace cleaner {
	
	export class Entry {
	    path: string;
	    name: string;
	    bytes: number;
	    files: number;
	    isDir: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Entry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.name = source["name"];
	        this.bytes = source["bytes"];
	        this.files = source["files"];
	        this.isDir = source["isDir"];
	    }
	}
	export class RuleResult {
	    ruleId: string;
	    category: string;
	    name: string;
	    description: string;
	    action: string;
	    risk: string;
	    requiresAdmin: boolean;
	    ruleEnabled: boolean;
	    available: boolean;
	    unavailableReason: string;
	    bytes: number;
	    files: number;
	    skipped: number;
	    entries: Entry[];
	    errors: string[];
	
	    static createFrom(source: any = {}) {
	        return new RuleResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ruleId = source["ruleId"];
	        this.category = source["category"];
	        this.name = source["name"];
	        this.description = source["description"];
	        this.action = source["action"];
	        this.risk = source["risk"];
	        this.requiresAdmin = source["requiresAdmin"];
	        this.ruleEnabled = source["ruleEnabled"];
	        this.available = source["available"];
	        this.unavailableReason = source["unavailableReason"];
	        this.bytes = source["bytes"];
	        this.files = source["files"];
	        this.skipped = source["skipped"];
	        this.entries = this.convertValues(source["entries"], Entry);
	        this.errors = source["errors"];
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
	export class CategoryResult {
	    id: string;
	    name: string;
	    bytes: number;
	    files: number;
	    rules: RuleResult[];
	
	    static createFrom(source: any = {}) {
	        return new CategoryResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.bytes = source["bytes"];
	        this.files = source["files"];
	        this.rules = this.convertValues(source["rules"], RuleResult);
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
	export class SkippedItem {
	    path: string;
	    reason: string;
	    bytes: number;
	
	    static createFrom(source: any = {}) {
	        return new SkippedItem(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.reason = source["reason"];
	        this.bytes = source["bytes"];
	    }
	}
	export class CleanReport {
	    taskId: string;
	    freedBytes: number;
	    deletedFiles: number;
	    deletedEntries: number;
	    skippedCount: number;
	    skipped: SkippedItem[];
	    errors: string[];
	    canceled: boolean;
	    durationMs: number;
	
	    static createFrom(source: any = {}) {
	        return new CleanReport(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.taskId = source["taskId"];
	        this.freedBytes = source["freedBytes"];
	        this.deletedFiles = source["deletedFiles"];
	        this.deletedEntries = source["deletedEntries"];
	        this.skippedCount = source["skippedCount"];
	        this.skipped = this.convertValues(source["skipped"], SkippedItem);
	        this.errors = source["errors"];
	        this.canceled = source["canceled"];
	        this.durationMs = source["durationMs"];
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
	
	export class Rule {
	    id: string;
	    category: string;
	    name: string;
	    description: string;
	    action: string;
	    paths: string[];
	    include: string[];
	    exclude: string[];
	    deleteMode: string;
	    requiresAdmin: boolean;
	    risk: string;
	    enabledByDefault: boolean;
	    builtin: boolean;
	    enabled: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Rule(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.category = source["category"];
	        this.name = source["name"];
	        this.description = source["description"];
	        this.action = source["action"];
	        this.paths = source["paths"];
	        this.include = source["include"];
	        this.exclude = source["exclude"];
	        this.deleteMode = source["deleteMode"];
	        this.requiresAdmin = source["requiresAdmin"];
	        this.risk = source["risk"];
	        this.enabledByDefault = source["enabledByDefault"];
	        this.builtin = source["builtin"];
	        this.enabled = source["enabled"];
	    }
	}
	
	export class ScanResult {
	    taskId: string;
	    categories: CategoryResult[];
	    totalBytes: number;
	    totalFiles: number;
	    adminRequired: boolean;
	    warnings: string[];
	    errors: string[];
	    canceled: boolean;
	    durationMs: number;
	
	    static createFrom(source: any = {}) {
	        return new ScanResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.taskId = source["taskId"];
	        this.categories = this.convertValues(source["categories"], CategoryResult);
	        this.totalBytes = source["totalBytes"];
	        this.totalFiles = source["totalFiles"];
	        this.adminRequired = source["adminRequired"];
	        this.warnings = source["warnings"];
	        this.errors = source["errors"];
	        this.canceled = source["canceled"];
	        this.durationMs = source["durationMs"];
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

export namespace config {
	
	export class CustomRule {
	    id: string;
	    name: string;
	    paths: string[];
	    include: string[];
	    exclude: string[];
	    deleteMode: string;
	    risk: string;
	    enabled: boolean;
	
	    static createFrom(source: any = {}) {
	        return new CustomRule(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.paths = source["paths"];
	        this.include = source["include"];
	        this.exclude = source["exclude"];
	        this.deleteMode = source["deleteMode"];
	        this.risk = source["risk"];
	        this.enabled = source["enabled"];
	    }
	}
	export class Config {
	    version: number;
	    theme: string;
	    disabledRules: string[];
	    enabledRules: string[];
	    customRules: CustomRule[];
	    exclusions: string[];
	    largeFileThresholdMB: number;
	    duplicateMinSizeMB: number;
	    logRetentionDays: number;
	    maintenanceDisabled: string[];
	    backupRetentionDays: number;
	    oldInstallerDays: number;
	    moduleRoots: {[key: string]: string[]};
	    fileDeleteMode: string;
	    includeMicrosoftTasks: boolean;
	    registryRestorePointPrompt: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Config(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.version = source["version"];
	        this.theme = source["theme"];
	        this.disabledRules = source["disabledRules"];
	        this.enabledRules = source["enabledRules"];
	        this.customRules = this.convertValues(source["customRules"], CustomRule);
	        this.exclusions = source["exclusions"];
	        this.largeFileThresholdMB = source["largeFileThresholdMB"];
	        this.duplicateMinSizeMB = source["duplicateMinSizeMB"];
	        this.logRetentionDays = source["logRetentionDays"];
	        this.maintenanceDisabled = source["maintenanceDisabled"];
	        this.backupRetentionDays = source["backupRetentionDays"];
	        this.oldInstallerDays = source["oldInstallerDays"];
	        this.moduleRoots = source["moduleRoots"];
	        this.fileDeleteMode = source["fileDeleteMode"];
	        this.includeMicrosoftTasks = source["includeMicrosoftTasks"];
	        this.registryRestorePointPrompt = source["registryRestorePointPrompt"];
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

export namespace duplicates {
	
	export class FileRef {
	    path: string;
	    bytes: number;
	
	    static createFrom(source: any = {}) {
	        return new FileRef(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.bytes = source["bytes"];
	    }
	}
	export class Group {
	    size: number;
	    hash: string;
	    files: FileRef[];
	
	    static createFrom(source: any = {}) {
	        return new Group(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.size = source["size"];
	        this.hash = source["hash"];
	        this.files = this.convertValues(source["files"], FileRef);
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
	export class Result {
	    groups: Group[];
	    duplicateBytes: number;
	    scannedFiles: number;
	    unreadable: number;
	    canceled: boolean;
	    durationMs: number;
	
	    static createFrom(source: any = {}) {
	        return new Result(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.groups = this.convertValues(source["groups"], Group);
	        this.duplicateBytes = source["duplicateBytes"];
	        this.scannedFiles = source["scannedFiles"];
	        this.unreadable = source["unreadable"];
	        this.canceled = source["canceled"];
	        this.durationMs = source["durationMs"];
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

export namespace largefiles {
	
	export class File {
	    path: string;
	    bytes: number;
	    // Go type: time
	    modTime: any;
	
	    static createFrom(source: any = {}) {
	        return new File(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.bytes = source["bytes"];
	        this.modTime = this.convertValues(source["modTime"], null);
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
	export class Result {
	    files: File[];
	    totalBytes: number;
	    scannedFiles: number;
	    skipped: number;
	    canceled: boolean;
	    durationMs: number;
	
	    static createFrom(source: any = {}) {
	        return new Result(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.files = this.convertValues(source["files"], File);
	        this.totalBytes = source["totalBytes"];
	        this.scannedFiles = source["scannedFiles"];
	        this.skipped = source["skipped"];
	        this.canceled = source["canceled"];
	        this.durationMs = source["durationMs"];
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

export namespace main {
	
	export class DuplicatesRequest {
	    roots: string[];
	    minSizeMB: number;
	
	    static createFrom(source: any = {}) {
	        return new DuplicatesRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.roots = source["roots"];
	        this.minSizeMB = source["minSizeMB"];
	    }
	}
	export class FileDeleteRequest {
	    paths: string[];
	    permanent: boolean;
	
	    static createFrom(source: any = {}) {
	        return new FileDeleteRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.paths = source["paths"];
	        this.permanent = source["permanent"];
	    }
	}
	export class LargeFilesRequest {
	    roots: string[];
	    thresholdMB: number;
	
	    static createFrom(source: any = {}) {
	        return new LargeFilesRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.roots = source["roots"];
	        this.thresholdMB = source["thresholdMB"];
	    }
	}

}

export namespace maintenance {
	
	export class OptionSpec {
	    key: string;
	    label: string;
	    type: string;
	    default: string;
	    riskNote: string;
	
	    static createFrom(source: any = {}) {
	        return new OptionSpec(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.key = source["key"];
	        this.label = source["label"];
	        this.type = source["type"];
	        this.default = source["default"];
	        this.riskNote = source["riskNote"];
	    }
	}
	export class ActionSpec {
	    name: string;
	    label: string;
	    options?: OptionSpec[];
	
	    static createFrom(source: any = {}) {
	        return new ActionSpec(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.label = source["label"];
	        this.options = this.convertValues(source["options"], OptionSpec);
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
	export class Backup {
	    id: string;
	    moduleId: string;
	    description: string;
	    // Go type: time
	    createdAt: any;
	    items: number;
	    dir: string;
	
	    static createFrom(source: any = {}) {
	        return new Backup(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.moduleId = source["moduleId"];
	        this.description = source["description"];
	        this.createdAt = this.convertValues(source["createdAt"], null);
	        this.items = source["items"];
	        this.dir = source["dir"];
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
	export class ExecuteRequest {
	    moduleId: string;
	    itemIds: string[];
	    action: string;
	    options: {[key: string]: string};
	
	    static createFrom(source: any = {}) {
	        return new ExecuteRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.moduleId = source["moduleId"];
	        this.itemIds = source["itemIds"];
	        this.action = source["action"];
	        this.options = source["options"];
	    }
	}
	export class Item {
	    id: string;
	    name: string;
	    detail: string;
	    path: string;
	    bytes: number;
	    risk: string;
	    requiresAdmin: boolean;
	    state: string;
	    selectedByDefault: boolean;
	    meta?: {[key: string]: string};
	
	    static createFrom(source: any = {}) {
	        return new Item(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.detail = source["detail"];
	        this.path = source["path"];
	        this.bytes = source["bytes"];
	        this.risk = source["risk"];
	        this.requiresAdmin = source["requiresAdmin"];
	        this.state = source["state"];
	        this.selectedByDefault = source["selectedByDefault"];
	        this.meta = source["meta"];
	    }
	}
	export class MaintenanceScanRequest {
	    modules: string[];
	    roots: string[];
	    options: {[key: string]: string};
	
	    static createFrom(source: any = {}) {
	        return new MaintenanceScanRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.modules = source["modules"];
	        this.roots = source["roots"];
	        this.options = source["options"];
	    }
	}
	export class Meta {
	    id: string;
	    group: string;
	    name: string;
	    description: string;
	    risk: string;
	    requiresAdmin: boolean;
	    defaultScan: boolean;
	    actions: ActionSpec[];
	    supportsBackup: boolean;
	    notice: string;
	
	    static createFrom(source: any = {}) {
	        return new Meta(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.group = source["group"];
	        this.name = source["name"];
	        this.description = source["description"];
	        this.risk = source["risk"];
	        this.requiresAdmin = source["requiresAdmin"];
	        this.defaultScan = source["defaultScan"];
	        this.actions = this.convertValues(source["actions"], ActionSpec);
	        this.supportsBackup = source["supportsBackup"];
	        this.notice = source["notice"];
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
	export class ModuleResult {
	    moduleId: string;
	    meta: Meta;
	    available: boolean;
	    unavailableReason: string;
	    bytes: number;
	    itemCount: number;
	    items: Item[];
	    warnings: string[];
	    errors: string[];
	    durationMs: number;
	
	    static createFrom(source: any = {}) {
	        return new ModuleResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.moduleId = source["moduleId"];
	        this.meta = this.convertValues(source["meta"], Meta);
	        this.available = source["available"];
	        this.unavailableReason = source["unavailableReason"];
	        this.bytes = source["bytes"];
	        this.itemCount = source["itemCount"];
	        this.items = this.convertValues(source["items"], Item);
	        this.warnings = source["warnings"];
	        this.errors = source["errors"];
	        this.durationMs = source["durationMs"];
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
	
	export class SkippedItem {
	    id: string;
	    reason: string;
	
	    static createFrom(source: any = {}) {
	        return new SkippedItem(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.reason = source["reason"];
	    }
	}
	export class Report {
	    taskId: string;
	    moduleId: string;
	    action: string;
	    freedBytes: number;
	    affected: number;
	    warnings: string[];
	    skipped: SkippedItem[];
	    errors: string[];
	    backupId: string;
	    restoreHint: string;
	    rebootRequired: boolean;
	    canceled: boolean;
	    durationMs: number;
	
	    static createFrom(source: any = {}) {
	        return new Report(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.taskId = source["taskId"];
	        this.moduleId = source["moduleId"];
	        this.action = source["action"];
	        this.freedBytes = source["freedBytes"];
	        this.affected = source["affected"];
	        this.warnings = source["warnings"];
	        this.skipped = this.convertValues(source["skipped"], SkippedItem);
	        this.errors = source["errors"];
	        this.backupId = source["backupId"];
	        this.restoreHint = source["restoreHint"];
	        this.rebootRequired = source["rebootRequired"];
	        this.canceled = source["canceled"];
	        this.durationMs = source["durationMs"];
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
	export class ScanResult {
	    taskId: string;
	    modules: ModuleResult[];
	    totalBytes: number;
	    totalItems: number;
	    adminRequired: boolean;
	    warnings: string[];
	    errors: string[];
	    canceled: boolean;
	    durationMs: number;
	
	    static createFrom(source: any = {}) {
	        return new ScanResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.taskId = source["taskId"];
	        this.modules = this.convertValues(source["modules"], ModuleResult);
	        this.totalBytes = source["totalBytes"];
	        this.totalItems = source["totalItems"];
	        this.adminRequired = source["adminRequired"];
	        this.warnings = source["warnings"];
	        this.errors = source["errors"];
	        this.canceled = source["canceled"];
	        this.durationMs = source["durationMs"];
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

