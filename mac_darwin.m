#import <AppKit/AppKit.h>
#import <Carbon/Carbon.h>
#import <Security/Security.h>
#import <UserNotifications/UserNotifications.h>
#import <VideoToolbox/VideoToolbox.h>
#import <objc/runtime.h>
#import <os/lock.h>

#include "mac_darwin.h"
#include "_cgo_export.h"

static __weak NSWindow *theWindow;

static struct {
	os_unfair_lock lock;
	int hidden, placed, x, y, w, h;
} seen = {OS_UNFAIR_LOCK_INIT};

static void onMain(dispatch_block_t f) { dispatch_async(dispatch_get_main_queue(), f); }

// ---- The window

static void show(void) {
	NSWindow *w = theWindow;
	[NSApp unhide:nil];
	if (w.miniaturized) [w deminiaturize:nil];
	[w makeKeyAndOrderFront:nil];
	[NSApp activateIgnoringOtherApps:YES];
}

static BOOL reopen(id self, SEL _cmd, NSApplication *app, BOOL visible) {
	show();
	return NO;
}

void macAttach(uintptr_t view, int x, int y, int w, int h, int onTop) {
	onMain(^{
		NSWindow *win = ((__bridge NSView *)(void *)view).window;
		if (win == nil) return;
		theWindow = win;
		win.releasedWhenClosed = NO;
		win.appearance = [NSAppearance appearanceNamed:NSAppearanceNameDarkAqua];
		win.titlebarAppearsTransparent = YES;
		win.backgroundColor = [NSColor colorWithSRGBRed:0x0A / 255.0 green:0x0D / 255.0 blue:0x10 / 255.0 alpha:1];
		if (w >= 200 && h >= 150) {
			NSRect r = NSMakeRect(x, y, w, h);
			for (NSScreen *s in NSScreen.screens) {
				if (NSIntersectsRect(s.visibleFrame, r)) { // only if that screen is still there
					[win setFrame:r display:YES];
					break;
				}
			}
		}
		if (onTop) win.level = NSFloatingWindowLevel;

		// Clicking the Dock icon brings a closed window back.
		id d = NSApp.delegate;
		if (d != nil) {
			class_addMethod([d class], @selector(applicationShouldHandleReopen:hasVisibleWindows:), (IMP)reopen, "c@:@c");
			[NSApp setDelegate:nil];
			[NSApp setDelegate:d];
		}
		[NSNotificationCenter.defaultCenter addObserverForName:NSApplicationWillTerminateNotification object:nil queue:nil
			usingBlock:^(NSNotification *n) { goLeaving(); }];
	});
}

void macWatch(void) {
	onMain(^{
		NSWindow *w = theWindow;
		if (w == nil) return;
		BOOL full = (w.styleMask & NSWindowStyleMaskFullScreen) != 0;
		BOOL hidden = !w.visible || w.miniaturized || NSApp.hidden;
		NSRect r = w.frame;
		os_unfair_lock_lock(&seen.lock);
		seen.hidden = hidden;
		seen.placed = !hidden && !full;
		if (seen.placed) {
			seen.x = r.origin.x, seen.y = r.origin.y, seen.w = r.size.width, seen.h = r.size.height;
		}
		os_unfair_lock_unlock(&seen.lock);
	});
}

int macHidden(void) {
	os_unfair_lock_lock(&seen.lock);
	int h = seen.hidden;
	os_unfair_lock_unlock(&seen.lock);
	return h;
}

int macPlace(int *x, int *y, int *w, int *h) {
	os_unfair_lock_lock(&seen.lock);
	int ok = seen.placed;
	*x = seen.x, *y = seen.y, *w = seen.w, *h = seen.h;
	os_unfair_lock_unlock(&seen.lock);
	return ok;
}

void macOnTop(int on) {
	onMain(^{
		theWindow.level = on ? NSFloatingWindowLevel : NSNormalWindowLevel;
		theWindow.titlebarAppearsTransparent = YES; // full screen undoes this
	});
}

void macShape(double ratio) {
	onMain(^{
		NSWindow *w = theWindow;
		if (w == nil) return;
		if (ratio <= 0) {
			w.contentResizeIncrements = NSMakeSize(1, 1); // this also lets go of the shape
			return;
		}
		w.contentAspectRatio = NSMakeSize(ratio, 1);
		if (w.styleMask & NSWindowStyleMaskFullScreen) return;
		NSSize now = w.contentView.frame.size;
		CGFloat h = round(now.width / ratio);
		if (fabs(h - now.height) < 1) return;
		NSRect f = w.frame; // keep the top edge where it is
		f.origin.y -= h - now.height;
		f.size.height += h - now.height;
		[w setFrame:f display:YES];
	});
}

void macShow(void) { onMain(^{ show(); }); }

void macHide(void) { onMain(^{ [theWindow orderOut:nil]; }); }

void macToggle(void) {
	onMain(^{
		if (NSApp.active && theWindow.visible && !theWindow.miniaturized) [theWindow orderOut:nil];
		else show();
	});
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

@interface PortholeTray : NSObject <NSMenuDelegate, UNUserNotificationCenterDelegate>
@property NSStatusItem *item;
@property NSMenuItem *line, *lineGap, *alerts, *keep;
@end

@implementation PortholeTray
- (void)open:(id)sender { show(); }
- (void)flipAlerts:(id)sender { goFlip(2); }
- (void)flipKeep:(id)sender { goFlip(3); }
- (void)quit:(id)sender { goQuit(); }
- (void)menuNeedsUpdate:(NSMenu *)menu {
	int o = goOptions();
	self.alerts.state = (o & 1) ? NSControlStateValueOn : NSControlStateValueOff;
	self.keep.state = (o & 2) ? NSControlStateValueOn : NSControlStateValueOff;
}
- (void)userNotificationCenter:(UNUserNotificationCenter *)c willPresentNotification:(UNNotification *)n
         withCompletionHandler:(void (^)(UNNotificationPresentationOptions))done {
	done(UNNotificationPresentationOptionBanner | UNNotificationPresentationOptionList | UNNotificationPresentationOptionSound);
}
- (void)userNotificationCenter:(UNUserNotificationCenter *)c didReceiveNotificationResponse:(UNNotificationResponse *)r
         withCompletionHandler:(void (^)(void))done {
	onMain(^{ show(); });
	done();
}
@end

static PortholeTray *tray;
static id awake;

static OSStatus hotKey(EventHandlerCallRef next, EventRef e, void *data) {
	macToggle();
	return noErr;
}

// A small porthole, drawn as a template so macOS colours it for the menu bar.
static NSImage *mark(void) {
	NSImage *i = [NSImage imageWithSize:NSMakeSize(18, 18) flipped:NO drawingHandler:^BOOL(NSRect r) {
		[NSColor.blackColor set];
		NSBezierPath *ring = [NSBezierPath bezierPathWithOvalInRect:NSMakeRect(2, 2, 14, 14)];
		ring.lineWidth = 1.6;
		[ring stroke];
		[[NSBezierPath bezierPathWithOvalInRect:NSMakeRect(5.4, 5.4, 7.2, 7.2)] fill];
		return YES;
	}];
	i.template = YES;
	return i;
}

static BOOL bundled(void) { return NSBundle.mainBundle.bundleIdentifier != nil; }

void macTray(void) {
	onMain(^{
		// Alerts have to work while the window is closed.
		awake = [NSProcessInfo.processInfo beginActivityWithOptions:NSActivityUserInitiatedAllowingIdleSystemSleep
			reason:@"Watching the print"];

		tray = [PortholeTray new];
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
		tray.alerts = [m addItemWithTitle:@"Print alerts" action:@selector(flipAlerts:) keyEquivalent:@""];
		tray.keep = [m addItemWithTitle:@"Camera on while printing" action:@selector(flipKeep:) keyEquivalent:@""];
		[m addItem:NSMenuItem.separatorItem];
		NSMenuItem *quit = [m addItemWithTitle:@"Quit" action:@selector(quit:) keyEquivalent:@""];
		open.target = tray.alerts.target = tray.keep.target = quit.target = tray;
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
			withCompletionHandler:nil];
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

int macDecode(void *d, const uint8_t *avcc, size_t n, macPicture *out) {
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

void macPictureFree(macPicture *p) {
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
