#import <AppKit/AppKit.h>
#import <Carbon/Carbon.h>
#import <ImageIO/ImageIO.h>
#import <QuartzCore/QuartzCore.h>
#import <Security/Security.h>
#import <UserNotifications/UserNotifications.h>
#import <VideoToolbox/VideoToolbox.h>

#include "mac_darwin.h"
#include "_cgo_export.h"

static void onMain(dispatch_block_t f) { dispatch_async(dispatch_get_main_queue(), f); }

// ---- The windows

static CGFloat top(void) { return NSMaxY(NSScreen.screens.firstObject.frame); } // the Mac counts from the bottom

static int mods(NSEvent *e) {
	NSEventModifierFlags f = e.modifierFlags;
	return (f & NSEventModifierFlagShift ? 1 : 0) | (f & NSEventModifierFlagControl ? 2 : 0) |
		(f & NSEventModifierFlagOption ? 4 : 0) | (f & NSEventModifierFlagCommand ? 8 : 0);
}

enum { moved, left, pressed, released };

@interface PortholeWindow : NSWindow <NSWindowDelegate>
@end

@interface PortholeView : NSView
@end

static uintptr_t idOf(NSWindow *w) { return (uintptr_t)(__bridge void *)w; }
static PortholeWindow *of(uintptr_t w) { return (__bridge PortholeWindow *)(void *)w; }

@implementation PortholeWindow
- (BOOL)canBecomeKeyWindow { return YES; }
- (BOOL)canBecomeMainWindow { return YES; }
- (NSRect)constrainFrameRect:(NSRect)r toScreen:(NSScreen *)s { return r; }
- (void)performClose:(id)sender { goClose(idOf(self)); }
- (void)performMiniaturize:(id)sender { [self miniaturize:sender]; }
- (BOOL)validateMenuItem:(NSMenuItem *)i { return YES; }
- (void)windowDidBecomeKey:(NSNotification *)n { goFocus(idOf(self), 1); }
- (void)windowDidResignKey:(NSNotification *)n { goFocus(idOf(self), 0); }
- (void)windowDidMiniaturize:(NSNotification *)n { goShown(idOf(self), 0); }
- (void)windowDidDeminiaturize:(NSNotification *)n { goShown(idOf(self), 1); }
- (void)windowDidChangeBackingProperties:(NSNotification *)n { goScale(idOf(self)); }
@end

@implementation PortholeView
- (BOOL)acceptsFirstResponder { return YES; }
- (BOOL)acceptsFirstMouse:(NSEvent *)e { return YES; }
- (BOOL)mouseDownCanMoveWindow { return NO; }
- (void)updateTrackingAreas {
	[super updateTrackingAreas];
	if (self.trackingAreas.count) return;
	[self addTrackingArea:[[NSTrackingArea alloc] initWithRect:NSZeroRect
		options:NSTrackingMouseMoved | NSTrackingMouseEnteredAndExited | NSTrackingActiveAlways | NSTrackingInVisibleRect
		owner:self userInfo:nil]];
}
- (void)tell:(int)kind event:(NSEvent *)e button:(int)b {
	// Where it was then, which on a busy Mac isn't where the mouse is by now.
	NSPoint p = kind == left ? [self.window convertPointFromScreen:NSEvent.mouseLocation] : e.locationInWindow;
	goMouse(idOf(self.window), kind, p.x, self.window.frame.size.height - p.y, b, mods(e));
}
- (void)mouseEntered:(NSEvent *)e { [self tell:moved event:e button:0]; }
- (void)mouseMoved:(NSEvent *)e { [self tell:moved event:e button:0]; }
- (void)mouseDragged:(NSEvent *)e { [self tell:moved event:e button:0]; }
- (void)rightMouseDragged:(NSEvent *)e { [self tell:moved event:e button:1]; }
- (void)otherMouseDragged:(NSEvent *)e { [self tell:moved event:e button:2]; }
- (void)mouseExited:(NSEvent *)e { [self tell:left event:e button:0]; }
- (void)mouseDown:(NSEvent *)e { [self tell:pressed event:e button:0]; }
- (void)mouseUp:(NSEvent *)e { [self tell:released event:e button:0]; }
- (void)rightMouseDown:(NSEvent *)e { [self tell:pressed event:e button:1]; }
- (void)rightMouseUp:(NSEvent *)e { [self tell:released event:e button:1]; }
- (void)otherMouseDown:(NSEvent *)e { [self tell:pressed event:e button:2]; }
- (void)otherMouseUp:(NSEvent *)e { [self tell:released event:e button:2]; }
- (void)scroll:(CGFloat)by event:(NSEvent *)e {
	NSPoint p = [self convertPoint:e.locationInWindow fromView:nil];
	goScroll(idOf(self.window), p.x, self.bounds.size.height - p.y, by, mods(e));
}
- (void)scrollWheel:(NSEvent *)e {
	if (e.scrollingDeltaY == 0 || e.momentumPhase != NSEventPhaseNone) return;
	CGFloat d = e.scrollingDeltaY;
	// One notch of a wheel is a step; a finger on glass goes in small ones.
	[self scroll:e.hasPreciseScrollingDeltas ? -d * 1.5 : (d > 0 ? -80 : 80) event:e];
}
- (void)magnifyWithEvent:(NSEvent *)e { [self scroll:-e.magnification * 360 event:e]; }
- (void)key:(NSEvent *)e down:(int)down {
	NSString *plain = e.charactersIgnoringModifiers, *text = e.characters;
	int c = plain.length ? [plain characterAtIndex:0] : 0;
	BOOL types = down && !(e.modifierFlags & (NSEventModifierFlagCommand | NSEventModifierFlagControl)) && text.length;
	if (types) {
		unichar t = [text characterAtIndex:0];
		types = t >= 0x20 && t != 0x7F && !(t >= 0xF700 && t <= 0xF8FF); // arrows and the like aren't words
	}
	goKey(idOf(self.window), e.keyCode, c, mods(e), down, types ? (char *)text.UTF8String : NULL);
}
- (void)keyDown:(NSEvent *)e { [self key:e down:1]; }
- (void)keyUp:(NSEvent *)e { [self key:e down:0]; }
- (BOOL)performKeyEquivalent:(NSEvent *)e {
	NSString *c = e.charactersIgnoringModifiers.lowercaseString;
	if ((e.modifierFlags & NSEventModifierFlagCommand) && c.length == 1 && [@"acvxz" containsString:c]) {
		[self key:e down:1];
		return YES;
	}
	return [super performKeyEquivalent:e];
}
@end

static NSMutableArray<PortholeWindow *> *windows; // keeps them alive

static NSRect rect(double x, double y, double w, double h) { return NSMakeRect(x, top() - y - h, w, h); }

uintptr_t macWindow(double x, double y, int placed, int onTop) {
	if (windows == nil) windows = [NSMutableArray new];
	if (!placed) {
		NSRect v = NSScreen.mainScreen.visibleFrame;
		x = NSMidX(v), y = top() - NSMidY(v);
	}
	PortholeWindow *w = [[PortholeWindow alloc] initWithContentRect:rect(x, y, 1, 1)
		styleMask:NSWindowStyleMaskBorderless | NSWindowStyleMaskMiniaturizable backing:NSBackingStoreBuffered defer:NO];
	w.releasedWhenClosed = NO;
	w.title = @"Porthole for Bambu";
	w.opaque = NO;
	w.backgroundColor = NSColor.clearColor;
	w.hasShadow = NO; // it's in the picture
	w.animationBehavior = NSWindowAnimationBehaviorNone;
	w.delegate = w;
	PortholeView *v = [PortholeView new];
	v.wantsLayer = YES;
	v.layer.contentsGravity = kCAGravityTopLeft;
	w.contentView = v;
	[w makeFirstResponder:v];
	[windows addObject:w];
	macLevel(idOf(w), onTop, 0);
	return idOf(w);
}

double macScale(uintptr_t win) { return of(win).backingScaleFactor; }

void macScreen(uintptr_t win, double *r) {
	NSWindow *w = of(win);
	NSScreen *s = w.screen;
	if (s == nil) { // beyond every edge: the nearest one
		CGFloat best = CGFLOAT_MAX;
		for (NSScreen *o in NSScreen.screens) {
			CGFloat d = hypot(NSMidX(o.frame) - NSMidX(w.frame), NSMidY(o.frame) - NSMidY(w.frame));
			if (d < best) best = d, s = o;
		}
	}
	NSRect both[] = {s.frame, s.visibleFrame};
	for (int i = 0; i < 2; i++, r += 4) {
		r[0] = both[i].origin.x, r[1] = top() - NSMaxY(both[i]), r[2] = both[i].size.width, r[3] = both[i].size.height;
	}
}

void macMouse(double *x, double *y) {
	NSPoint p = NSEvent.mouseLocation;
	*x = p.x, *y = top() - p.y;
}

void macMove(uintptr_t win, double x, double y) { [of(win) setFrameTopLeftPoint:NSMakePoint(x, top() - y)]; }

void macCorner(uintptr_t win, double *x, double *y) {
	NSRect f = of(win).frame;
	*x = f.origin.x, *y = top() - NSMaxY(f);
}

int macUnderMouse(uintptr_t win) {
	return [NSWindow windowNumberAtPoint:NSEvent.mouseLocation belowWindowWithWindowNumber:0] == of(win).windowNumber;
}

int macPicture(uintptr_t win, void *bgra, int w, int h, double scale, int place, double x, double y) {
	NSWindow *me = of(win);
	static CGColorSpaceRef space;
	if (space == NULL) space = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
	CFDataRef data = CFDataCreate(NULL, bgra, (CFIndex)w * h * 4);
	if (data == NULL) return 0;
	CGDataProviderRef from = CGDataProviderCreateWithCFData(data);
	CGImageRef img = CGImageCreate(w, h, 8, 32, (size_t)w * 4, space,
		(CGBitmapInfo)kCGBitmapByteOrder32Little | (CGBitmapInfo)kCGImageAlphaPremultipliedFirst, from, NULL, false, kCGRenderingIntentDefault);
	CGDataProviderRelease(from);
	CFRelease(data);
	if (img == NULL) return 0;
	[CATransaction begin];
	CATransaction.disableActions = YES;
	NSRect f = me.frame;
	NSSize size = NSMakeSize(ceil(w / scale), ceil(h / scale));
	if (!place) x = f.origin.x, y = top() - NSMaxY(f);
	NSRect want = rect(x, y, size.width, size.height);
	if (!NSEqualRects(want, f)) [me setFrame:want display:NO];
	CALayer *l = me.contentView.layer;
	l.contentsScale = scale;
	l.contents = (__bridge id)img;
	[CATransaction commit];
	CGImageRelease(img);
	return 1;
}

void macShow(uintptr_t win) {
	NSWindow *w = of(win);
	if (NSApp.hidden) [NSApp unhideWithoutActivation];
	if (w.miniaturized) [w deminiaturize:nil];
	[w makeKeyAndOrderFront:nil];
	[NSApp activateIgnoringOtherApps:YES];
}

void macHide(uintptr_t win) {
	[of(win) orderOut:nil];
	for (NSWindow *w in windows) if (w.visible) return;
	[NSApp hide:nil]; // the app that was in front before gets the keys back
}

void macMinimise(uintptr_t win) { [of(win) miniaturize:nil]; }

void macClose(uintptr_t win) {
	PortholeWindow *w = of(win);
	w.delegate = nil;
	[w close];
	[windows removeObject:w];
}

void macLevel(uintptr_t win, int onTop, int full) {
	PortholeWindow *w = of(win);
	w.level = full ? NSMainMenuWindowLevel + 1 : onTop ? NSFloatingWindowLevel : NSNormalWindowLevel;
	// On top means over another app's full screen, too.
	w.collectionBehavior = onTop && !full ? NSWindowCollectionBehaviorCanJoinAllSpaces | NSWindowCollectionBehaviorFullScreenAuxiliary
		: NSWindowCollectionBehaviorManaged | NSWindowCollectionBehaviorParticipatesInCycle;
}

void macIgnore(uintptr_t win, int on) { of(win).ignoresMouseEvents = on; }

void macCursor(int which) {
	NSCursor *c = NSCursor.arrowCursor;
	SEL corner = NULL;
	switch (which) {
	case 1: c = NSCursor.pointingHandCursor; break;
	case 2: c = NSCursor.IBeamCursor; break;
	case 3: c = NSCursor.openHandCursor; break;
	case 10: case 11: c = NSCursor.resizeLeftRightCursor; break;
	case 12: case 15: c = NSCursor.resizeUpDownCursor; break;
	case 13: case 17: corner = NSSelectorFromString(@"_windowResizeNorthWestSouthEastCursor"); break;
	case 14: case 16: corner = NSSelectorFromString(@"_windowResizeNorthEastSouthWestCursor"); break;
	}
	if (corner) { // the Mac draws these but only names them for itself
		c = NSCursor.crosshairCursor;
		if ([NSCursor respondsToSelector:corner]) {
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Warc-performSelector-leaks"
			id got = [NSCursor performSelector:corner];
#pragma clang diagnostic pop
			if ([got isKindOfClass:NSCursor.class]) c = got;
		}
	}
	[c set];
}

char *macPaste(void) {
	NSString *s = [NSPasteboard.generalPasteboard stringForType:NSPasteboardTypeString];
	return s ? strdup(s.UTF8String) : NULL;
}

void macCopy(const char *s) {
	NSPasteboard *p = NSPasteboard.generalPasteboard;
	[p clearContents];
	[p setString:@(s) forType:NSPasteboardTypeString];
}

// ---- The wallpaper

char *macWallpaperName(void) {
	@autoreleasepool {
		NSURL *u = [NSWorkspace.sharedWorkspace desktopImageURLForScreen:NSScreen.mainScreen ?: NSScreen.screens.firstObject];
		NSString *p = u.path;
		BOOL folder = NO;
		if (p == nil || ![NSFileManager.defaultManager fileExistsAtPath:p isDirectory:&folder] || folder) return NULL;
		// macOS would ask before letting us into these, which a blur isn't worth.
		for (NSString *d in @[@"Desktop", @"Documents", @"Downloads", @"Pictures/Photos Library.photoslibrary", @"Library/Mobile Documents"])
			if ([p hasPrefix:[NSHomeDirectory() stringByAppendingPathComponent:d]]) return NULL;
		return strdup(p.UTF8String);
	}
}

int macWallpaper(const char *path, uint8_t *rgba, int most, int *w, int *h) {
	@autoreleasepool {
		CGImageSourceRef s = CGImageSourceCreateWithURL((__bridge CFURLRef)[NSURL fileURLWithPath:@(path)], NULL);
		if (s == NULL) return 0;
		CGImageRef img = CGImageSourceCreateThumbnailAtIndex(s, 0, (__bridge CFDictionaryRef)@{
			(id)kCGImageSourceCreateThumbnailFromImageAlways: @YES, (id)kCGImageSourceThumbnailMaxPixelSize: @(most)});
		CFRelease(s);
		if (img == NULL) return 0;
		*w = MIN(most, (int)CGImageGetWidth(img)), *h = MIN(most, (int)CGImageGetHeight(img));
		CGColorSpaceRef space = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
		CGContextRef c = CGBitmapContextCreate(rgba, *w, *h, 8, (size_t)most * 4, space, (CGBitmapInfo)kCGImageAlphaPremultipliedLast);
		CGColorSpaceRelease(space);
		if (c) CGContextDrawImage(c, CGRectMake(0, 0, *w, *h), img);
		if (c) CGContextRelease(c);
		CGImageRelease(img);
		return c != NULL;
	}
}

int macActivateOther(void) {
	NSString *me = NSBundle.mainBundle.bundleIdentifier;
	if (me == nil) return 0;
	for (NSRunningApplication *a in [NSRunningApplication runningApplicationsWithBundleIdentifier:me]) {
		if (a.processIdentifier != getpid()) {
			[a activateWithOptions:NSApplicationActivateAllWindows];
			return 1;
		}
	}
	return 0;
}

// ---- The menu bar

@interface PortholeTray : NSObject <NSApplicationDelegate, NSMenuDelegate, UNUserNotificationCenterDelegate>
@property NSStatusItem *item;
@property NSMenuItem *line, *lineGap, *alerts, *keep;
@end

@implementation PortholeTray
- (void)open:(id)sender { goOpen(); }
- (void)add:(id)sender { goAdd(); }
- (void)flipAlerts:(id)sender { goFlip(2); }
- (void)flipKeep:(id)sender { goFlip(3); }
- (void)quit:(id)sender { goQuit(); }
- (void)menuNeedsUpdate:(NSMenu *)menu {
	int o = goOptions();
	self.alerts.state = (o & 1) ? NSControlStateValueOn : NSControlStateValueOff;
	self.keep.state = (o & 2) ? NSControlStateValueOn : NSControlStateValueOff;
}
- (BOOL)applicationShouldHandleReopen:(NSApplication *)a hasVisibleWindows:(BOOL)any {
	goOpen();
	return NO;
}
- (BOOL)applicationShouldTerminateAfterLastWindowClosed:(NSApplication *)a { return NO; }
- (NSApplicationTerminateReply)applicationShouldTerminate:(NSApplication *)a {
	goQuit(); // lets go of the cameras, then ends
	return NSTerminateLater;
}
- (void)applicationDidHide:(NSNotification *)n { [self shown:0]; }
- (void)applicationDidUnhide:(NSNotification *)n { [self shown:1]; }
- (void)shown:(int)on {
	for (NSWindow *w in windows.copy) if (!on || w.visible) goShown(idOf(w), on);
}
- (void)applicationDidChangeScreenParameters:(NSNotification *)n { goScreens(); }
- (BOOL)applicationSupportsSecureRestorableState:(NSApplication *)a { return YES; }
- (void)userNotificationCenter:(UNUserNotificationCenter *)c willPresentNotification:(UNNotification *)n
         withCompletionHandler:(void (^)(UNNotificationPresentationOptions))done {
	done(UNNotificationPresentationOptionBanner | UNNotificationPresentationOptionList | UNNotificationPresentationOptionSound);
}
- (void)userNotificationCenter:(UNUserNotificationCenter *)c didReceiveNotificationResponse:(UNNotificationResponse *)r
         withCompletionHandler:(void (^)(void))done {
	goOpen();
	done();
}
@end

static PortholeTray *tray;
static id awake;

static OSStatus hotKey(EventHandlerCallRef next, EventRef e, void *data) {
	goToggle();
	return noErr;
}

// The app's icon in one colour: a template, so macOS colours it for the menu bar.
static NSImage *mark(void) {
	NSImage *i = [NSImage imageWithSize:NSMakeSize(18, 18) flipped:NO drawingHandler:^BOOL(NSRect r) {
		[NSColor.blackColor set];
		NSBezierPath *ring = [NSBezierPath bezierPathWithOvalInRect:NSMakeRect(1.75, 1.75, 14.5, 14.5)];
		ring.lineWidth = 1.5;
		[ring stroke];
		NSBezierPath *head = [NSBezierPath bezierPath]; // the print head
		[head moveToPoint:NSMakePoint(6, 15)];
		[head lineToPoint:NSMakePoint(12, 15)];
		[head lineToPoint:NSMakePoint(12, 11.5)];
		[head lineToPoint:NSMakePoint(9.75, 8)];
		[head lineToPoint:NSMakePoint(8.25, 8)];
		[head lineToPoint:NSMakePoint(6, 11.5)];
		[head closePath];
		[head fill];
		[[NSBezierPath bezierPathWithRoundedRect:NSMakeRect(5, 5, 8, 2) xRadius:1 yRadius:1] fill]; // what it lays
		return YES;
	}];
	i.template = YES;
	return i;
}

void macMenu(uintptr_t win) {
	[tray.item.menu popUpMenuPositioningItem:nil atLocation:NSEvent.mouseLocation inView:nil];
}

// The menus at the top of the screen, mostly for their keys.
static NSMenu *bar(void) {
	NSMenu *bar = [NSMenu new], *app = [NSMenu new], *win = [[NSMenu alloc] initWithTitle:@"Window"];
	[app addItemWithTitle:@"About Porthole for Bambu" action:@selector(orderFrontStandardAboutPanel:) keyEquivalent:@""];
	[app addItem:NSMenuItem.separatorItem];
	[app addItemWithTitle:@"Hide Porthole for Bambu" action:@selector(hide:) keyEquivalent:@"h"];
	[app addItem:NSMenuItem.separatorItem];
	[app addItemWithTitle:@"Quit Porthole for Bambu" action:@selector(terminate:) keyEquivalent:@"q"];
	[win addItemWithTitle:@"Add a widget" action:@selector(add:) keyEquivalent:@"n"].target = tray;
	[win addItemWithTitle:@"Minimise" action:@selector(performMiniaturize:) keyEquivalent:@"m"];
	[win addItemWithTitle:@"Close" action:@selector(performClose:) keyEquivalent:@"w"];
	for (NSMenu *m in @[app, win]) {
		NSMenuItem *i = [NSMenuItem new];
		i.submenu = m;
		[bar addItem:i];
	}
	return bar;
}

void macStart(void) {
	[NSApplication sharedApplication];
	NSApp.activationPolicy = NSApplicationActivationPolicyRegular;
	NSApp.appearance = nil;
	tray = [PortholeTray new];
	NSApp.delegate = tray;
	NSApp.mainMenu = bar();
}

void macRun(void) { [NSApp run]; }

void macNudge(void) { onMain(^{ goCalls(); }); }

static BOOL bundled(void) { return NSBundle.mainBundle.bundleIdentifier != nil; }

void macTray(void) {
	onMain(^{
		// Alerts have to work while the window is closed.
		awake = [NSProcessInfo.processInfo beginActivityWithOptions:NSActivityUserInitiatedAllowingIdleSystemSleep
			reason:@"Watching the print"];

		tray.item = [NSStatusBar.systemStatusBar statusItemWithLength:NSSquareStatusItemLength];
		tray.item.button.image = mark();
		tray.item.button.toolTip = @"Porthole for Bambu";
		NSMenu *m = [NSMenu new];
		m.delegate = tray;
		m.autoenablesItems = NO;
		tray.line = [m addItemWithTitle:@"" action:nil keyEquivalent:@""];
		tray.line.enabled = NO;
		tray.lineGap = NSMenuItem.separatorItem;
		[m addItem:tray.lineGap];
		tray.line.hidden = tray.lineGap.hidden = YES;
		NSMenuItem *open = [m addItemWithTitle:@"Open Porthole" action:@selector(open:) keyEquivalent:@"p"];
		open.keyEquivalentModifierMask = NSEventModifierFlagControl | NSEventModifierFlagOption;
		NSMenuItem *add = [m addItemWithTitle:@"Add a widget" action:@selector(add:) keyEquivalent:@""];
		[m addItem:NSMenuItem.separatorItem];
		tray.alerts = [m addItemWithTitle:@"Print alerts" action:@selector(flipAlerts:) keyEquivalent:@""];
		tray.keep = [m addItemWithTitle:@"Camera on while printing" action:@selector(flipKeep:) keyEquivalent:@""];
		[m addItem:NSMenuItem.separatorItem];
		NSMenuItem *quit = [m addItemWithTitle:@"Quit" action:@selector(quit:) keyEquivalent:@""];
		open.target = add.target = tray.alerts.target = tray.keep.target = quit.target = tray;
		tray.item.menu = m;

		EventTypeSpec t = {kEventClassKeyboard, kEventHotKeyPressed};
		InstallApplicationEventHandler(hotKey, 1, &t, NULL, NULL);
		EventHotKeyRef ref;
		EventHotKeyID id = {'PRTH', 1};
		RegisterEventHotKey(kVK_ANSI_P, controlKey | optionKey, id, GetApplicationEventTarget(), 0, &ref);

		if (bundled()) UNUserNotificationCenter.currentNotificationCenter.delegate = tray;
	});
}

void macTip(const char *s) {
	NSString *t = @(s);
	onMain(^{
		tray.line.title = t;
		tray.line.hidden = tray.lineGap.hidden = t.length == 0;
		tray.item.button.toolTip = t.length ? [@"Porthole for Bambu\n" stringByAppendingString:t] : @"Porthole for Bambu";
	});
}

void macNotify(const char *title, const char *body) {
	NSString *t = @(title), *b = @(body);
	if (!bundled()) return;
	UNUserNotificationCenter *c = UNUserNotificationCenter.currentNotificationCenter;
	// macOS asks the first time there is something to say, not at start.
	[c requestAuthorizationWithOptions:UNAuthorizationOptionAlert | UNAuthorizationOptionSound completionHandler:^(BOOL ok, NSError *e) {
		if (!ok) {
			fprintf(stderr, "notifications not allowed: %s\n", e.localizedDescription.UTF8String ?: "declined");
			return;
		}
		UNMutableNotificationContent *n = [UNMutableNotificationContent new];
		n.title = t, n.body = b, n.sound = UNNotificationSound.defaultSound;
		[c addNotificationRequest:[UNNotificationRequest requestWithIdentifier:NSUUID.UUID.UUIDString content:n trigger:nil]
			withCompletionHandler:^(NSError *e) {
				if (e) fprintf(stderr, "notification not shown: %s\n", e.localizedDescription.UTF8String);
			}];
	}];
}

// ---- The Keychain

int macKey(uint8_t *key, size_t n) {
	@autoreleasepool {
		NSDictionary *who = @{(id)kSecClass: (id)kSecClassGenericPassword, (id)kSecAttrService: @"Porthole for Bambu",
			(id)kSecAttrAccount: @"settings key"};
		NSMutableDictionary *ask = [who mutableCopy];
		ask[(id)kSecReturnData] = @YES;
		CFTypeRef got = NULL;
		OSStatus s = SecItemCopyMatching((__bridge CFDictionaryRef)ask, &got);
		if (s == errSecSuccess) {
			NSData *d = CFBridgingRelease(got);
			if (d.length != n) return 0;
			memcpy(key, d.bytes, n);
			return 1;
		}
		if (s != errSecItemNotFound) {
			fprintf(stderr, "Keychain: %d\n", (int)s);
			return 0;
		}
		if (SecRandomCopyBytes(kSecRandomDefault, n, key) != errSecSuccess) return 0;
		NSMutableDictionary *add = [who mutableCopy];
		add[(id)kSecValueData] = [NSData dataWithBytes:key length:n];
		add[(id)kSecAttrLabel] = @"Porthole for Bambu";
		s = SecItemAdd((__bridge CFDictionaryRef)add, NULL);
		if (s != errSecSuccess) fprintf(stderr, "Keychain: %d\n", (int)s);
		return s == errSecSuccess;
	}
}

// ---- Decoding, with the Mac's own video hardware

typedef struct {
	VTDecompressionSessionRef session;
	CMVideoFormatDescriptionRef format;
	CVImageBufferRef last;
	OSStatus status;
} decoderState;

static void decoded(void *ref, void *frame, OSStatus s, VTDecodeInfoFlags f, CVImageBufferRef img, CMTime t, CMTime d) {
	decoderState *me = ref;
	me->status = s;
	if (s == noErr && img != NULL) {
		if (me->last) CVPixelBufferRelease(me->last);
		me->last = CVPixelBufferRetain(img);
	}
}

void *macDecoderNew(const uint8_t *sps, size_t spsLen, const uint8_t *pps, size_t ppsLen, int full, int *status) {
	decoderState *me = calloc(1, sizeof *me);
	const uint8_t *sets[] = {sps, pps};
	size_t sizes[] = {spsLen, ppsLen};
	OSStatus s = CMVideoFormatDescriptionCreateFromH264ParameterSets(NULL, 2, sets, sizes, 4, &me->format);
	if (s == noErr) {
		OSType kind = full ? kCVPixelFormatType_420YpCbCr8BiPlanarFullRange : kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange;
		NSDictionary *want = @{(id)kCVPixelBufferPixelFormatTypeKey: @(kind)};
		VTDecompressionOutputCallbackRecord cb = {decoded, me};
		s = VTDecompressionSessionCreate(NULL, me->format, NULL, (__bridge CFDictionaryRef)want, &cb, &me->session);
	}
	*status = (int)s;
	if (s != noErr) {
		macDecoderFree(me);
		return NULL;
	}
	VTSessionSetProperty(me->session, kVTDecompressionPropertyKey_RealTime, kCFBooleanTrue);
	return me;
}

int macDecode(void *d, const uint8_t *avcc, size_t n, macFrame *out) {
	decoderState *me = d;
	CMBlockBufferRef block = NULL;
	CMSampleBufferRef sample = NULL;
	OSStatus s = CMBlockBufferCreateWithMemoryBlock(NULL, NULL, n, NULL, NULL, 0, n, kCMBlockBufferAssureMemoryNowFlag, &block);
	if (s == noErr) s = CMBlockBufferReplaceDataBytes(avcc, block, 0, n);
	if (s == noErr) s = CMSampleBufferCreateReady(NULL, block, me->format, 1, 0, NULL, 1, &n, &sample);
	if (s == noErr) {
		me->status = noErr;
		s = VTDecompressionSessionDecodeFrame(me->session, sample, 0, NULL, NULL); // waits for the picture
		if (s == noErr) s = me->status;
	}
	if (sample) CFRelease(sample);
	if (block) CFRelease(block);
	if (s != noErr || me->last == NULL) return (int)s;

	CVImageBufferRef img = me->last;
	me->last = NULL;
	CVPixelBufferLockBaseAddress(img, kCVPixelBufferLock_ReadOnly);
	out->image = img;
	out->y = CVPixelBufferGetBaseAddressOfPlane(img, 0);
	out->uv = CVPixelBufferGetBaseAddressOfPlane(img, 1);
	out->yStride = CVPixelBufferGetBytesPerRowOfPlane(img, 0);
	out->uvStride = CVPixelBufferGetBytesPerRowOfPlane(img, 1);
	out->width = CVPixelBufferGetWidth(img);
	out->height = CVPixelBufferGetHeight(img);
	return 0;
}

void macPictureFree(macFrame *p) {
	if (p->image == NULL) return;
	CVPixelBufferUnlockBaseAddress(p->image, kCVPixelBufferLock_ReadOnly);
	CVPixelBufferRelease(p->image);
	p->image = NULL;
}

void macDecoderFree(void *d) {
	decoderState *me = d;
	if (me->session) {
		VTDecompressionSessionInvalidate(me->session);
		CFRelease(me->session);
	}
	if (me->format) CFRelease(me->format);
	if (me->last) CVPixelBufferRelease(me->last);
	free(me);
}
