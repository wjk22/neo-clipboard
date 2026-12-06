//go:build darwin && cgo

// What nclip asks of macOS, in Objective-C; cocoa_darwin.m has it.

#ifndef NCLIP_COCOA_H
#define NCLIP_COCOA_H

#include <stdint.h>
#include <stdlib.h>

// nclipCopy is what was on the pasteboard at one reading. What it points to
// is freed with nclipFree.
typedef struct {
	long count;   // the pasteboard's change count before the reading
	int failed;   // the pasteboard did not say what it holds
	int moved;    // something else was copied during the reading: this is no copy
	int own;      // nclip put it there
	int marked;   // the copying program flagged it as confidential
	int tooLong;  // a text over the limit: none of it was taken
	int leftHTML, leftRTF;
	char *text;
	void *html; long htmlLen;
	void *rtf; long rtfLen;
	char *files;  // the paths, a line each
	void *png; long pngLen;
	char *source;
} nclipCopy;

long nclipCount(const char *name);
void nclipRelease(const char *name);
void nclipRead(const char *name, long maxText, long maxRich, nclipCopy *out);
void nclipFree(nclipCopy *c);
long nclipWrite(const char *name, const void *mark, int markLen, int private, const char *text, const void *html, long htmlLen, const void *rtf, long rtfLen, const char *files, const void *png, long pngLen);
int nclipMine(const char *name, const void *mark, int markLen);
void nclipPutAdd(const char *type, const void *data, long len);
int nclipPutEnd(const char *name);
void *nclipData(const char *name, const char *type, long *len);
char *nclipReadText(const void *png, long len, char **why);
void nclipStart(void);
void nclipSetHotkey(int code, int modifiers);
void nclipTray(const void *png, long len, const char *tip);
void nclipMenuBegin(void);
void nclipMenuAdd(int number, const char *text, int checked, int line, int grey);
void nclipMenuShow(void);
void nclipPlace(uintptr_t view, int w, int h);
void nclipMove(uintptr_t view, int x, int y, int w, int h);
void nclipAway(uintptr_t view);
int nclipFront(void);
int nclipTrusted(int ask);
void nclipCmdV(void);
int nclipHeld(void);
int nclipDark(void);
void nclipHint(const char *title, const char *text, double seconds);

#endif
