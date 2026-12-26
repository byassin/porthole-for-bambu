#include <stdint.h>
#include <stddef.h>

// The window
void macAttach(uintptr_t view, int x, int y, int w, int h, int onTop);
void macWatch(void);                                        // refreshes what the next two report
int macHidden(void);
int macPlace(int *x, int *y, int *w, int *h);
void macOnTop(int on);
void macShape(double ratio);
void macShow(void);
void macHide(void);
void macToggle(void);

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
} macPicture;
void *macDecoderNew(const uint8_t *sps, size_t spsLen, const uint8_t *pps, size_t ppsLen, int full, int *status);
int macDecode(void *d, const uint8_t *avcc, size_t n, macPicture *out); // 0 is fine; out->image may be NULL
void macPictureFree(macPicture *p);
void macDecoderFree(void *d);
