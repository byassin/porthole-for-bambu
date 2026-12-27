#pragma once
#include <stdint.h>
#include <stddef.h>

// Places are in points from the top left of the main screen.

void macStart(void);
void macRun(void);
void macNudge(void); // has goCalls run on the main thread

// The windows, all on the main thread
uintptr_t macWindow(double x, double y, int placed, int onTop);
double macScale(uintptr_t win);
void macScreen(uintptr_t win, double *r);                   // the whole screen, and the part without menu bar and Dock
void macMouse(double *x, double *y);
void macMove(uintptr_t win, double x, double y);
void macCorner(uintptr_t win, double *x, double *y);
int macUnderMouse(uintptr_t win);
int macPicture(uintptr_t win, void *bgra, int w, int h, double scale, int place, double x, double y);
void macShow(uintptr_t win);
void macHide(uintptr_t win);
void macMinimise(uintptr_t win);
void macClose(uintptr_t win);
void macLevel(uintptr_t win, int onTop, int full);
void macIgnore(uintptr_t win, int on);
void macCursor(int which);
void macMenu(uintptr_t win);
char *macPaste(void);
void macCopy(const char *s);

char *macWallpaperName(void);
int macWallpaper(const char *path, uint8_t *rgba, int most, int *w, int *h);

// The menu bar, notifications and the shortcut
void macTray(void);
void macTip(const char *s);
void macNotify(const char *title, const char *body);

int macActivateOther(void);

// The key in the Keychain: 1 found or made, 0 not
int macKey(uint8_t *key, size_t n);

// Decoding
typedef struct {
	void *image;
	const uint8_t *y, *uv;
	size_t yStride, uvStride, width, height;
} macFrame;
void *macDecoderNew(const uint8_t *sps, size_t spsLen, const uint8_t *pps, size_t ppsLen, int full, int *status);
int macDecode(void *d, const uint8_t *avcc, size_t n, macFrame *out); // 0 is fine; out->image may be NULL
void macPictureFree(macFrame *p);
void macDecoderFree(void *d);
