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

