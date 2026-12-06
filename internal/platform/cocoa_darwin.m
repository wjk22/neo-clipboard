//go:build darwin && cgo


#import <Cocoa/Cocoa.h>
#import <Carbon/Carbon.h>
#import <Vision/Vision.h>
#import <ApplicationServices/ApplicationServices.h>

#import "cocoa_darwin.h"
#import "_cgo_export.h"

// What nclip asks of macOS, in Objective-C: the pasteboard, the text in a
// picture, and for nclipd the hotkey, the icon in the menu bar, the place of
// the popup's window, the program in front and the typing of Cmd+V.
//
// What touches the application or a window is done on the main thread, which
// is the one that runs the application; the callers are told what came of it
// through the functions of desk_darwin.go.


// ---- the pasteboard

// ownType is on the pasteboard with everything nclip puts there, and holds
// that write's mark. The two below it are how programs tell clipboard
// histories that a copy is confidential, or not one to keep
// (nspasteboard.org); sourceType names the program that copied, where a
// program says so. macOS itself says of no copy who made it.
static NSString *const ownType = @"net.sn-s.nclip";
static NSString *const concealedType = @"org.nspasteboard.ConcealedType";
static NSString *const transientType = @"org.nspasteboard.TransientType";
static NSString *const passwordType = @"com.agilebits.onepassword"; // 1Password, before it took up the first
static NSString *const sourceType = @"org.nspasteboard.source";

// board is the pasteboard of a name, or without one the clipboard.
static NSPasteboard *board(const char *name) {
	if (name == NULL) return [NSPasteboard generalPasteboard];
	return [NSPasteboard pasteboardWithName:[NSString stringWithUTF8String:name]];
}

long nclipCount(const char *name) {
	@autoreleasepool { return (long)board(name).changeCount; }
}

void nclipRelease(const char *name) {
	@autoreleasepool { [board(name) releaseGlobally]; }
}

static void *bytesOf(NSData *data) {
	void *out = malloc(data.length ? data.length : 1);
	memcpy(out, data.bytes, data.length);
	return out;
}

// nclipRead takes a copy off the pasteboard: files, or a text, or a
// picture, in this order, as everywhere. A text of more than maxText bytes
// is not taken, and only when the text is taken are its HTML and RTF asked
// for, each left out if it is over maxRich.
static void readInto(NSPasteboard *pb, long maxText, long maxRich, nclipCopy *out) {
	{
		NSArray<NSPasteboardType> *types = pb.types;
		if (types == nil) {
			out->failed = 1;
			return;
		}
		if ([types containsObject:ownType]) {
			out->own = 1;
			return;
		}
		out->marked = [types containsObject:concealedType] || [types containsObject:transientType] || [types containsObject:passwordType];
		if ([types containsObject:sourceType]) {
			NSString *source = [pb stringForType:sourceType];
			if (source.length > 0) out->source = strdup(source.UTF8String);
		}
		NSArray<NSURL *> *urls = [pb readObjectsForClasses:@[NSURL.class] options:@{NSPasteboardURLReadingFileURLsOnlyKey: @YES}];
		if (urls.count > 0) {
			NSMutableArray<NSString *> *paths = [NSMutableArray array];
			for (NSURL *url in urls) {
				if (url.path.length > 0) [paths addObject:url.path];
			}
			if (paths.count == urls.count) {
				out->files = strdup([paths componentsJoinedByString:@"\n"].UTF8String);
				return;
			}
		}
		NSString *text = [pb stringForType:NSPasteboardTypeString];
		if (text != nil) {
			if (maxText > 0 && [text lengthOfBytesUsingEncoding:NSUTF8StringEncoding] > (NSUInteger)maxText) {
				out->tooLong = 1;
				return;
			}
			if ([text stringByTrimmingCharactersInSet:NSCharacterSet.whitespaceAndNewlineCharacterSet].length > 0) {
				const char *utf8 = text.UTF8String;
				if (utf8 != NULL) out->text = strdup(utf8);
			}
		}
		if (out->text != NULL) {
			NSData *html = [types containsObject:NSPasteboardTypeHTML] ? [pb dataForType:NSPasteboardTypeHTML] : nil;
			if (html.length > (NSUInteger)maxRich && maxRich > 0) {
				out->leftHTML = 1;
			} else if (html.length > 0) {
				out->html = bytesOf(html);
				out->htmlLen = (long)html.length;
			}
			NSData *rtf = [types containsObject:NSPasteboardTypeRTF] ? [pb dataForType:NSPasteboardTypeRTF] : nil;
			if (rtf.length > (NSUInteger)maxRich && maxRich > 0) {
				out->leftRTF = 1;
			} else if (rtf.length > 0) {
				out->rtf = bytesOf(rtf);
				out->rtfLen = (long)rtf.length;
			}
			return;
		}
		// Most programs offer a PNG; a TIFF, which every program on a Mac
		// can make, is made one.
		NSData *png = [types containsObject:NSPasteboardTypePNG] ? [pb dataForType:NSPasteboardTypePNG] : nil;
		if (png.length == 0 && [types containsObject:NSPasteboardTypeTIFF]) {
			NSData *tiff = [pb dataForType:NSPasteboardTypeTIFF];
			NSBitmapImageRep *rep = tiff.length > 0 ? [NSBitmapImageRep imageRepWithData:tiff] : nil;
			png = [rep representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
		}
		if (png.length > 0) {
			out->png = bytesOf(png);
			out->pngLen = (long)png.length;
		}
	}
}

// What a copy comes in and what is in it are asked for one after the other,
// and another copy can come between the two: a password manager's after a
// plain one, whose content would be taken without its flag. So a reading
// counts only if the change count is the same after it as before.
void nclipRead(const char *name, long maxText, long maxRich, nclipCopy *out) {
	@autoreleasepool {
		memset(out, 0, sizeof *out);
		NSPasteboard *pb = board(name);
		out->count = (long)pb.changeCount;
		readInto(pb, maxText, maxRich, out);
		out->moved = (long)pb.changeCount != out->count;
	}
}

void nclipFree(nclipCopy *c) {
	free(c->text); free(c->html); free(c->rtf); free(c->files); free(c->png); free(c->source);
	memset(c, 0, sizeof *c);
}

// nclipWrite makes something the pasteboard's content, with nclip's marker
// that holds the write's mark, and for a private one with what keeps it out
// of other clipboard histories. It returns the change count the pasteboard
// has with it, or -1.
long nclipWrite(const char *name, const void *mark, int markLen, int private,
		const char *text, const void *html, long htmlLen, const void *rtf, long rtfLen,
		const char *files, const void *png, long pngLen) {
	@autoreleasepool {
		NSPasteboard *pb = board(name);
		NSPasteboardItem *first = [[NSPasteboardItem alloc] init];
		NSMutableArray<NSPasteboardItem *> *items = [NSMutableArray arrayWithObject:first];
		[first setData:[NSData dataWithBytes:mark length:markLen] forType:ownType];
		if (private) [first setString:@"" forType:concealedType];
		if (files != NULL) {
			// The files for programs that take files, their paths for the rest.
			NSString *all = [NSString stringWithUTF8String:files];
			NSArray<NSString *> *paths = [all componentsSeparatedByString:@"\n"];
			for (NSUInteger i = 0; i < paths.count; i++) {
				NSPasteboardItem *item = first;
				if (i > 0) {
					item = [[NSPasteboardItem alloc] init];
					[items addObject:item];
				}
				[item setString:[NSURL fileURLWithPath:paths[i]].absoluteString forType:NSPasteboardTypeFileURL];
			}
			[first setString:all forType:NSPasteboardTypeString];
		} else if (png != NULL) {
			[first setData:[NSData dataWithBytes:png length:pngLen] forType:NSPasteboardTypePNG];
		} else {
			if (html != NULL) [first setData:[NSData dataWithBytes:html length:htmlLen] forType:NSPasteboardTypeHTML];
			if (rtf != NULL) [first setData:[NSData dataWithBytes:rtf length:rtfLen] forType:NSPasteboardTypeRTF];
			[first setString:[NSString stringWithUTF8String:text ? text : ""] forType:NSPasteboardTypeString];
		}
		[pb clearContents];
		if (![pb writeObjects:items]) {
			[pb clearContents]; // half a copy must not stay there
			return -1;
		}
		return (long)pb.changeCount;
	}
}

// nclipMine reports whether the pasteboard is still the write with a mark.
int nclipMine(const char *name, const void *mark, int markLen) {
	@autoreleasepool {
		NSData *there = [board(name) dataForType:ownType];
		return there != nil && [there isEqualToData:[NSData dataWithBytes:mark length:markLen]];
	}
}

// nclipPutAdd, nclipPutEnd and nclipData are for the tests, which can't
// speak to macOS themselves: forms onto a pasteboard as any program would
// put them, one after the other and then all at once, and one form read
// back, with a length of -1 where the pasteboard has none of that kind.
static NSPasteboardItem *putting;

void nclipPutAdd(const char *type, const void *data, long len) {
	@autoreleasepool {
		if (putting == nil) putting = [[NSPasteboardItem alloc] init];
		[putting setData:[NSData dataWithBytes:data length:len] forType:[NSString stringWithUTF8String:type]];
	}
}

int nclipPutEnd(const char *name) {
	@autoreleasepool {
		NSPasteboard *pb = board(name);
		[pb clearContents];
		BOOL ok = putting != nil && [pb writeObjects:@[putting]];
		putting = nil;
		return ok;
	}
}

void *nclipData(const char *name, const char *type, long *len) {
	@autoreleasepool {
		NSData *data = [board(name) dataForType:[NSString stringWithUTF8String:type]];
		*len = data == nil ? -1 : (long)data.length;
		return data == nil ? NULL : bytesOf(data);
	}
}

// ---- the text in a picture

// nclipReadText has Vision read a picture, here on this computer. It returns
// the lines it found, or NULL and why.
char *nclipReadText(const void *png, long len, char **why) {
	@autoreleasepool {
		VNImageRequestHandler *handler = [[VNImageRequestHandler alloc] initWithData:[NSData dataWithBytes:png length:len] options:@{}];
		VNRecognizeTextRequest *request = [[VNRecognizeTextRequest alloc] init];
		request.recognitionLevel = VNRequestTextRecognitionLevelAccurate;
		request.usesLanguageCorrection = NO;
		if (@available(macOS 13.0, *)) request.automaticallyDetectsLanguage = YES;
		NSError *error = nil;
		if (![handler performRequests:@[request] error:&error]) {
			*why = strdup((error.localizedDescription ?: @"Vision could not read the picture").UTF8String);
			return NULL;
		}
		NSMutableArray<NSString *> *lines = [NSMutableArray array];
		for (VNRecognizedTextObservation *found in request.results) {
			VNRecognizedText *best = [found topCandidates:1].firstObject;
			if (best.string.length > 0) [lines addObject:best.string];
		}
		return strdup([lines componentsJoinedByString:@"\n"].UTF8String);
	}
}

// ---- the application

static void onMain(void (^work)(void)) { dispatch_async(dispatch_get_main_queue(), work); }

@interface NclipHand : NSObject
@end

static NclipHand *hand;
static NSStatusItem *statusItem;
static NSMenu *statusMenu;
static EventHotKeyRef hotKey;
static NSPanel *hintPanel;
static int hintNumber;

@implementation NclipHand
- (void)clicked:(id)sender {
	NSEvent *e = NSApp.currentEvent;
	if (e.type == NSEventTypeRightMouseUp || (e.modifierFlags & NSEventModifierFlagControl)) {
		goTrayMenu();
	} else {
		goTrayClick();
	}
}
- (void)chosen:(NSMenuItem *)item { goMenuChoice((int)item.tag); }
- (void)activated:(NSNotification *)note {
	NSRunningApplication *app = note.userInfo[NSWorkspaceApplicationKey];
	goActivated((int)app.processIdentifier);
}
@end

static OSStatus hotKeyPressed(EventHandlerCallRef next, EventRef event, void *context) {
	goHotkey();
	return noErr;
}

// background makes a background program of this one: no icon in the Dock,
// no menu bar of its own, so that no Cmd+Q in the popup ends the watcher,
// and the program that was in front before it started is in front again.
static void background(void) {
	[NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
	[NSApp setMainMenu:nil];
	[NSApp hide:nil];
}

// nclipStart does that, now and once more when the application has
// finished launching, which is when the window library makes an ordinary
// program of it. It begins to hear which program comes to the front, and
// the hotkey.
void nclipStart(void) {
	onMain(^{
		background();
		[[NSNotificationCenter defaultCenter] addObserverForName:NSApplicationDidFinishLaunchingNotification object:nil
			queue:nil usingBlock:^(NSNotification *note) { onMain(^{ background(); }); }];
		hand = [[NclipHand alloc] init];
		[[[NSWorkspace sharedWorkspace] notificationCenter] addObserver:hand selector:@selector(activated:)
			name:NSWorkspaceDidActivateApplicationNotification object:nil];
		goActivated((int)[[NSWorkspace sharedWorkspace] frontmostApplication].processIdentifier);
		EventTypeSpec pressed = {kEventClassKeyboard, kEventHotKeyPressed};
		InstallApplicationEventHandler(&hotKeyPressed, 1, &pressed, NULL, NULL);
	});
}

// nclipSetHotkey makes a key with the keys held with it the hotkey, in place
// of the one before, and says through goHotkeySet whether the system took
// it. A code below 0 is no hotkey. The key left of the 1 has another code
// on a keyboard with the European arrangement of keys.
void nclipSetHotkey(int code, int modifiers) {
	onMain(^{
		if (hotKey != NULL) {
			UnregisterEventHotKey(hotKey);
			hotKey = NULL;
		}
		if (code < 0) return;
		int key = code;
		if (key == kVK_ANSI_Grave && KBGetLayoutType(LMGetKbdType()) == kKeyboardISO) key = kVK_ISO_Section;
		EventHotKeyID name = {'nclp', 1};
		goHotkeySet((int)RegisterEventHotKey(key, modifiers, name, GetApplicationEventTarget(), 0, &hotKey));
	});
}

// nclipTray shows nclip's icon in the menu bar, or changes it.
void nclipTray(const void *png, long len, const char *tip) {
	@autoreleasepool {
		NSData *file = [NSData dataWithBytes:png length:len];
		NSString *says = [NSString stringWithUTF8String:tip];
		onMain(^{
			if (statusItem == nil) {
				statusItem = [[NSStatusBar systemStatusBar] statusItemWithLength:NSSquareStatusItemLength];
				statusItem.button.target = hand;
				statusItem.button.action = @selector(clicked:);
				[statusItem.button sendActionOn:NSEventMaskLeftMouseUp | NSEventMaskRightMouseUp];
			}
			NSImage *icon = [[NSImage alloc] initWithData:file];
			icon.size = NSMakeSize(18, 18);
			statusItem.button.image = icon;
			statusItem.button.toolTip = says;
		});
	}
}

// The icon's menu is put together while goTrayMenu runs, on the main thread.
void nclipMenuBegin(void) { statusMenu = [[NSMenu alloc] init]; statusMenu.autoenablesItems = NO; }

void nclipMenuAdd(int number, const char *text, int checked, int line, int grey) {
	if (line) {
		[statusMenu addItem:[NSMenuItem separatorItem]];
		return;
	}
	NSMenuItem *item = [[NSMenuItem alloc] initWithTitle:[NSString stringWithUTF8String:text] action:@selector(chosen:) keyEquivalent:@""];
	item.target = hand;
	item.tag = number;
	item.state = checked ? NSControlStateValueOn : NSControlStateValueOff;
	item.enabled = !grey;
	[statusMenu addItem:item];
}

void nclipMenuShow(void) {
	statusItem.menu = statusMenu;
	[statusItem.button performClick:nil];
	statusItem.menu = nil;
}

// top is a rectangle of the screens' coordinates, which count upwards from
// the lower left of the first screen, as one that counts downwards from its
// upper left, which is how nclip's popup counts.
static void topDown(NSRect r, int *out) {
	CGFloat height = NSScreen.screens.firstObject.frame.size.height;
	out[0] = (int)lround(r.origin.x);
	out[1] = (int)lround(height - r.origin.y - r.size.height);
	out[2] = (int)lround(r.size.width);
	out[3] = (int)lround(r.size.height);
}

// nclipPlace puts the popup's window where the mouse pointer is, at a size,
// as far inward as it takes for all of it to be on that screen, above the
// other windows, and gives it the keyboard. goPlaced is told where it is
// and what the screen leaves to programs.
void nclipPlace(uintptr_t view, int w, int h) {
	CFTypeRef kept = CFRetain((CFTypeRef)view);
	onMain(^{
		NSWindow *window = [(__bridge NSView *)kept window];
		CFRelease(kept);
		if (window == nil) return;
		NSPoint mouse = [NSEvent mouseLocation];
		NSScreen *screen = NSScreen.mainScreen;
		for (NSScreen *s in NSScreen.screens) {
			if (NSMouseInRect(mouse, s.frame, NO)) screen = s;
		}
		if (screen == nil) screen = NSScreen.screens.firstObject; // a program without a window in front has no main screen
		if (screen == nil) return;
		// No larger than the screen leaves room for: a small one shows less of the list.
		NSRect work = screen.visibleFrame, frame = NSMakeRect(0, 0, MIN(w, NSWidth(work)), MIN(h, NSHeight(work)));
		frame.origin.x = MAX(NSMinX(work), MIN(mouse.x, NSMaxX(work) - frame.size.width));
		frame.origin.y = MAX(NSMinY(work), MIN(mouse.y - frame.size.height, NSMaxY(work) - frame.size.height));
		window.level = NSFloatingWindowLevel;
		window.collectionBehavior = NSWindowCollectionBehaviorMoveToActiveSpace | NSWindowCollectionBehaviorFullScreenAuxiliary;
		window.movable = NO;
		window.styleMask &= ~(NSWindowStyleMaskResizable | NSWindowStyleMaskMiniaturizable);
		[window setFrame:frame display:YES];
		[NSApp activateIgnoringOtherApps:YES];
		[window makeKeyAndOrderFront:nil];
		int at[4], room[4];
		topDown(frame, at);
		topDown(work, room);
		goPlaced(view, at[0], at[1], at[2], at[3], room[0], room[1], room[2], room[3]);
	});
}

// nclipMove gives the popup's window another place and size.
void nclipMove(uintptr_t view, int x, int y, int w, int h) {
	CFTypeRef kept = CFRetain((CFTypeRef)view);
	onMain(^{
		NSWindow *window = [(__bridge NSView *)kept window];
		CFRelease(kept);
		if (window == nil) return;
		CGFloat height = NSScreen.screens.firstObject.frame.size.height;
		[window setFrame:NSMakeRect(x, height - y - h, w, h) display:YES];
	});
}

// nclipAway takes the popup's window off the screen and nclipd out of the
// way: the program that was in front before the popup is in front again.
void nclipAway(uintptr_t view) {
	CFTypeRef kept = CFRetain((CFTypeRef)view);
	onMain(^{
		[[(__bridge NSView *)kept window] orderOut:nil];
		CFRelease(kept);
		[NSApp hide:nil];
	});
}

int nclipFront(void) {
	@autoreleasepool { return (int)[[NSWorkspace sharedWorkspace] frontmostApplication].processIdentifier; }
}

// nclipTrusted reports whether macOS lets this program type; asking, it has
// macOS show its own dialog that leads to the setting.
int nclipTrusted(int ask) {
	@autoreleasepool {
		if (!ask) return AXIsProcessTrusted();
		NSDictionary *options = @{(__bridge NSString *)kAXTrustedCheckOptionPrompt: @YES};
		return AXIsProcessTrustedWithOptions((__bridge CFDictionaryRef)options);
	}
}

// nclipCmdV types Cmd+V, to the program in front.
void nclipCmdV(void) {
	CGEventSourceRef source = CGEventSourceCreate(kCGEventSourceStateCombinedSessionState);
	CGEventRef down = CGEventCreateKeyboardEvent(source, kVK_ANSI_V, true);
	CGEventRef up = CGEventCreateKeyboardEvent(source, kVK_ANSI_V, false);
	// Both or neither: half a key press is none.
	if (down != NULL && up != NULL) {
		CGEventSetFlags(down, kCGEventFlagMaskCommand);
		CGEventSetFlags(up, kCGEventFlagMaskCommand);
		CGEventPost(kCGSessionEventTap, down);
		CGEventPost(kCGSessionEventTap, up);
	}
	if (down != NULL) CFRelease(down);
	if (up != NULL) CFRelease(up);
	if (source != NULL) CFRelease(source);
}

// nclipHeld reports whether Shift, Control, Option or Command is down.
int nclipHeld(void) {
	CGEventFlags flags = CGEventSourceFlagsState(kCGEventSourceStateCombinedSessionState);
	return (flags & (kCGEventFlagMaskShift | kCGEventFlagMaskControl | kCGEventFlagMaskAlternate | kCGEventFlagMaskCommand)) != 0;
}

int nclipDark(void) {
	@autoreleasepool {
		return [[[NSUserDefaults standardUserDefaults] stringForKey:@"AppleInterfaceStyle"] isEqualToString:@"Dark"];
	}
}

// nclipHint shows a few words near the top of the screen the pointer is on,
// over everything, for some seconds; it takes neither the keyboard nor the
// mouse. A new one takes the place of the one before.
void nclipHint(const char *title, const char *text, double seconds) {
	@autoreleasepool {
		NSString *head = [NSString stringWithUTF8String:title], *body = [NSString stringWithUTF8String:text];
		onMain(^{
			if (hintPanel != nil) [hintPanel orderOut:nil];
			int number = ++hintNumber;
			NSTextField *first = [NSTextField labelWithString:head];
			first.font = [NSFont systemFontOfSize:14 weight:NSFontWeightSemibold];
			NSTextField *second = [NSTextField wrappingLabelWithString:body];
			second.font = [NSFont systemFontOfSize:13];
			second.textColor = NSColor.secondaryLabelColor;
			second.preferredMaxLayoutWidth = 380;
			NSStackView *lines = [NSStackView stackViewWithViews:@[first, second]];
			lines.orientation = NSUserInterfaceLayoutOrientationVertical;
			lines.alignment = NSLayoutAttributeLeading;
			lines.spacing = 3;
			lines.edgeInsets = NSEdgeInsetsMake(12, 16, 12, 16);
			NSSize size = lines.fittingSize;
			NSVisualEffectView *back = [[NSVisualEffectView alloc] initWithFrame:NSMakeRect(0, 0, size.width, size.height)];
			back.material = NSVisualEffectMaterialHUDWindow;
			back.state = NSVisualEffectStateActive;
			back.blendingMode = NSVisualEffectBlendingModeBehindWindow;
			back.wantsLayer = YES;
			back.layer.cornerRadius = 12;
			back.layer.masksToBounds = YES;
			lines.frame = back.bounds;
			[back addSubview:lines];
			NSPanel *panel = [[NSPanel alloc] initWithContentRect:back.frame
				styleMask:NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel backing:NSBackingStoreBuffered defer:NO];
			panel.opaque = NO;
			panel.backgroundColor = NSColor.clearColor;
			panel.hasShadow = YES;
			panel.level = NSStatusWindowLevel;
			panel.ignoresMouseEvents = YES;
			panel.hidesOnDeactivate = NO;
			panel.canHide = NO; // nclipd hides itself when its popup goes, and the note stays
			panel.collectionBehavior = NSWindowCollectionBehaviorCanJoinAllSpaces | NSWindowCollectionBehaviorFullScreenAuxiliary;
			panel.contentView = back;
			panel.releasedWhenClosed = NO;
			NSPoint mouse = [NSEvent mouseLocation];
			NSScreen *screen = NSScreen.mainScreen;
			for (NSScreen *s in NSScreen.screens) {
				if (NSMouseInRect(mouse, s.frame, NO)) screen = s;
			}
			if (screen == nil) screen = NSScreen.screens.firstObject;
			if (screen == nil) return;
			NSRect work = screen.visibleFrame;
			[panel setFrameOrigin:NSMakePoint(NSMidX(work) - size.width / 2, NSMaxY(work) - size.height - 24)];
			// nclipd hid itself when its popup went, and a hidden program
			// shows no window.
			if (NSApp.hidden) [NSApp unhideWithoutActivation];
			[panel orderFrontRegardless];
			hintPanel = panel;
			dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(seconds * NSEC_PER_SEC)), dispatch_get_main_queue(), ^{
				if (number == hintNumber) {
					[hintPanel orderOut:nil];
					hintPanel = nil;
				}
			});
		});
	}
}
