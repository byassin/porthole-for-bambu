// A hand for the Mac build's own checks: hand move|click|double|right|drag|scroll|key|type ...
// cc -framework ApplicationServices -o hand hand.c
#include <ApplicationServices/ApplicationServices.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

static void send(CGEventRef e) { CGEventPost(kCGHIDEventTap, e), CFRelease(e), usleep(30000); }
static void mouse(CGEventType t, double x, double y, int button, int count) {
	CGEventRef e = CGEventCreateMouseEvent(NULL, t, CGPointMake(x, y), button);
	CGEventSetIntegerValueField(e, kCGMouseEventClickState, count);
	send(e);
}

int main(int n, char **a) {
	double x = n > 2 ? atof(a[2]) : 0, y = n > 3 ? atof(a[3]) : 0;
	if (!strcmp(a[1], "key")) { // code, then the modifier flags
		for (int down = 1; down >= 0; down--) {
			CGEventRef e = CGEventCreateKeyboardEvent(NULL, atoi(a[2]), down);
			CGEventSetFlags(e, n > 3 ? strtoull(a[3], NULL, 0) : 0);
			send(e);
		}
		return 0;
	}
	if (!strcmp(a[1], "screen")) { // the sharpest mode this wide, or a list of them
		const void *k[] = {kCGDisplayShowDuplicateLowResolutionModes}, *v[] = {kCFBooleanTrue};
		CFDictionaryRef all = CFDictionaryCreate(NULL, k, v, 1, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
		CFArrayRef modes = CGDisplayCopyAllDisplayModes(CGMainDisplayID(), all);
		CGDisplayModeRef best = NULL;
		for (CFIndex i = 0; i < CFArrayGetCount(modes); i++) {
			CGDisplayModeRef m = (CGDisplayModeRef)CFArrayGetValueAtIndex(modes, i);
			printf("%zux%zu@%zu ", CGDisplayModeGetWidth(m), CGDisplayModeGetHeight(m), CGDisplayModeGetPixelWidth(m) / CGDisplayModeGetWidth(m));
			if (CGDisplayModeGetWidth(m) == (size_t)x && (!best || CGDisplayModeGetPixelWidth(m) > CGDisplayModeGetPixelWidth(best))) best = m;
		}
		printf("\n");
		return best ? CGDisplaySetDisplayMode(CGMainDisplayID(), best, NULL) : 1;
	}
	if (!strcmp(a[1], "type")) {
		for (const char *c = a[2]; *c; c++)
			for (int down = 1; down >= 0; down--) {
				CGEventRef e = CGEventCreateKeyboardEvent(NULL, 0, down);
				UniChar u = *c;
				CGEventKeyboardSetUnicodeString(e, 1, &u);
				send(e);
			}
		return 0;
	}
	mouse(kCGEventMouseMoved, x - 2, y, 0, 0), mouse(kCGEventMouseMoved, x, y, 0, 0);
	usleep(150000);
	if (!strcmp(a[1], "click") || !strcmp(a[1], "double"))
		for (int i = 1; i <= (a[1][0] == 'd' ? 2 : 1); i++) mouse(kCGEventLeftMouseDown, x, y, 0, i), mouse(kCGEventLeftMouseUp, x, y, 0, i);
	if (!strcmp(a[1], "right")) mouse(kCGEventRightMouseDown, x, y, 1, 1), mouse(kCGEventRightMouseUp, x, y, 1, 1);
	if (!strcmp(a[1], "drag")) {
		double dx = atof(a[4]), dy = atof(a[5]);
		mouse(kCGEventLeftMouseDown, x, y, 0, 1);
		for (int i = 1; i <= 12; i++) mouse(kCGEventLeftMouseDragged, x + dx * i / 12, y + dy * i / 12, 0, 1);
		usleep(150000);
		mouse(kCGEventLeftMouseUp, x + dx, y + dy, 0, 1);
	}
	if (!strcmp(a[1], "scroll"))
		for (int i = 0; i < abs(atoi(a[4])); i++) send(CGEventCreateScrollWheelEvent(NULL, kCGScrollEventUnitLine, 1, atoi(a[4]) > 0 ? 1 : -1));
	return 0;
}
