//go:build darwin

package main

/*
#cgo CFLAGS: -x objective-c -fobjc-arc -mmacosx-version-min=10.13
#cgo LDFLAGS: -framework Cocoa -mmacosx-version-min=10.13
#import <Cocoa/Cocoa.h>

// SnetDragRegionView is a transparent AppKit view that owns the title-bar drag
// area. Doing this natively avoids the WKWebView event path entirely, which is
// the path that intermittently stops receiving mouse events after a native
// window drag.
@interface SnetDragRegionView : NSView
@end

@implementation SnetDragRegionView
- (BOOL)acceptsFirstMouse:(NSEvent *)event {
    (void)event;
    return YES;
}
- (void)mouseDown:(NSEvent *)event {
    if (event.clickCount == 2) {
        [self.window zoom:nil];
        return;
    }
    [self.window performWindowDragWithEvent:event];
}
@end

// SnetSSHDragRegionView owns the SSH window's title-bar drag area. Its
// hitTest excludes interactive controls reported by the web UI so button
// clicks still pass through to the WebView while blank header/title space
// drags the native window.
@interface SnetSSHDragRegionView : NSView
@property (nonatomic, copy) NSArray<NSValue *> *exclusionRects;
@property (nonatomic, strong) NSLayoutConstraint *heightConstraint;
@property (nonatomic, assign) double leftInset;
@end

@implementation SnetSSHDragRegionView
- (BOOL)isFlipped {
    return YES;
}
- (BOOL)acceptsFirstMouse:(NSEvent *)event {
    (void)event;
    return YES;
}
- (NSView *)hitTest:(NSPoint)point {
    NSView *hit = [super hitTest:point];
    if (hit != self) {
        return hit;
    }
    NSPoint local = [self convertPoint:point fromView:self.superview];
    double absX = local.x + self.leftInset;
    double absY = local.y;
    for (NSValue *value in self.exclusionRects) {
        NSRect r = value.rectValue;
        if (absX >= NSMinX(r) && absX <= NSMaxX(r) && absY >= NSMinY(r) && absY <= NSMaxY(r)) {
            return nil;
        }
    }
    return self;
}
- (void)mouseDown:(NSEvent *)event {
    if (event.clickCount == 2) {
        [self.window zoom:nil];
        return;
    }
    [self.window performWindowDragWithEvent:event];
}
@end

static void snetInstallSSHDragRegion(void *nativeWindow, double left, double height) {
    NSWindow *window = (__bridge NSWindow *)nativeWindow;
    if (window == nil) {
        return;
    }
    NSView *content = [window contentView];
    if (content == nil) {
        return;
    }
    SnetSSHDragRegionView *existing = nil;
    for (NSView *subview in [content subviews]) {
        if ([subview isKindOfClass:[SnetSSHDragRegionView class]]) {
            existing = (SnetSSHDragRegionView *)subview;
            break;
        }
    }
    if (existing != nil) {
        existing.leftInset = left;
        return;
    }
    SnetSSHDragRegionView *view = [[SnetSSHDragRegionView alloc] initWithFrame:NSZeroRect];
    view.translatesAutoresizingMaskIntoConstraints = NO;
    view.leftInset = left;
    view.exclusionRects = @[];
    NSLayoutConstraint *heightConstraint = [view.heightAnchor constraintEqualToConstant:height];
    view.heightConstraint = heightConstraint;
    [content addSubview:view positioned:NSWindowAbove relativeTo:nil];
    [NSLayoutConstraint activateConstraints:@[
        [view.topAnchor constraintEqualToAnchor:content.topAnchor],
        [view.leadingAnchor constraintEqualToAnchor:content.leadingAnchor constant:left],
        [view.trailingAnchor constraintEqualToAnchor:content.trailingAnchor],
        heightConstraint,
    ]];
}

static void snetSetSSHDragRegionHeight(void *nativeWindow, double height) {
    NSWindow *window = (__bridge NSWindow *)nativeWindow;
    if (window == nil || height <= 0) {
        return;
    }
    NSView *content = [window contentView];
    if (content == nil) {
        return;
    }
    for (NSView *subview in [content subviews]) {
        if ([subview isKindOfClass:[SnetSSHDragRegionView class]]) {
            SnetSSHDragRegionView *view = (SnetSSHDragRegionView *)subview;
            if (view.heightConstraint != nil) {
                view.heightConstraint.constant = height;
            }
            return;
        }
    }
}

static void snetUpdateSSHDragRegions(void *nativeWindow, const double *rects, int count) {
    NSWindow *window = (__bridge NSWindow *)nativeWindow;
    if (window == nil) {
        return;
    }
    NSView *content = [window contentView];
    if (content == nil) {
        return;
    }
    SnetSSHDragRegionView *view = nil;
    for (NSView *subview in [content subviews]) {
        if ([subview isKindOfClass:[SnetSSHDragRegionView class]]) {
            view = (SnetSSHDragRegionView *)subview;
            break;
        }
    }
    if (view == nil) {
        return;
    }
    NSMutableArray<NSValue *> *values = [NSMutableArray arrayWithCapacity:(NSUInteger)count];
    for (int i = 0; i < count; i++) {
        NSRect r = NSMakeRect(rects[i * 4], rects[i * 4 + 1], rects[i * 4 + 2], rects[i * 4 + 3]);
        [values addObject:[NSValue valueWithRect:r]];
    }
    view.exclusionRects = values;
}

static double snetTrafficLightCenterY(void *nativeWindow) {
    NSWindow *window = (__bridge NSWindow *)nativeWindow;
    if (window == nil) {
        return 0;
    }
    NSView *content = [window contentView];
    NSButton *zoom = [window standardWindowButton:NSWindowZoomButton];
    if (content == nil || zoom == nil) {
        return 0;
    }
    NSRect r = [zoom convertRect:zoom.bounds toView:content];
    if (r.size.height <= 0) {
        return 0;
    }
    if ([content isFlipped]) {
        return NSMidY(r);
    }
    return content.bounds.size.height - NSMidY(r);
}

static void snetInstallDragRegion(void *nativeWindow, double left, double right, double height) {
    NSWindow *window = (__bridge NSWindow *)nativeWindow;
    if (window == nil) {
        return;
    }
    NSView *content = [window contentView];
    if (content == nil) {
        return;
    }
    NSView *existing = nil;
    for (NSView *subview in [content subviews]) {
        if ([subview isKindOfClass:[SnetDragRegionView class]]) {
            existing = subview;
            break;
        }
    }
    if (existing != nil) {
        [existing removeFromSuperview];
    }

    SnetDragRegionView *view = [[SnetDragRegionView alloc] initWithFrame:NSZeroRect];
    view.translatesAutoresizingMaskIntoConstraints = NO;
    [content addSubview:view];
    [NSLayoutConstraint activateConstraints:@[
        [view.topAnchor constraintEqualToAnchor:content.topAnchor],
        [view.leadingAnchor constraintEqualToAnchor:content.leadingAnchor constant:left],
        [view.trailingAnchor constraintEqualToAnchor:content.trailingAnchor constant:-right],
        [view.heightAnchor constraintEqualToConstant:height],
    ]];
}
*/
import "C"

import "unsafe"

// installMacDragRegion adds the native drag handle above the WebView content.
// A 96pt left inset clears the traffic lights; a 200pt right inset keeps the
// refresh/settings/logout controls outside the drag region. Keep the overlay
// to a narrow blank band: the content column is centered at max 552px, so a
// wide right inset avoids covering the header action buttons.
func installMacDragRegion(window unsafe.Pointer) {
	if window == nil {
		return
	}
	C.snetInstallDragRegion(window, C.double(96), C.double(200), C.double(48))
}

// installMacViewerDragRegion keeps the viewer's back button clear of the
// traffic lights and leaves the right-side status/count controls interactive.
func installMacViewerDragRegion(window unsafe.Pointer) {
	if window == nil {
		return
	}
	C.snetInstallDragRegion(window, C.double(176), C.double(260), C.double(48))
}

// installMacSSHDragRegion adds a native drag handle across both SSH pane
// headers. The left inset clears the traffic lights; interactive control
// rectangles are reported from the web UI via updateMacSSHDragRegions.
func installMacSSHDragRegion(window unsafe.Pointer) {
	if window == nil {
		return
	}
	C.snetInstallSSHDragRegion(window, C.double(96), C.double(44))
}

func updateMacSSHDragRegionHeight(window unsafe.Pointer, height float64) {
	if window == nil || height <= 0 {
		return
	}
	C.snetSetSSHDragRegionHeight(window, C.double(height))
}

func updateMacSSHDragRegions(window unsafe.Pointer, rects []macDragRect) {
	if window == nil {
		return
	}
	if len(rects) == 0 {
		C.snetUpdateSSHDragRegions(window, nil, 0)
		return
	}
	flat := make([]C.double, 0, len(rects)*4)
	for _, r := range rects {
		flat = append(flat, C.double(r.X), C.double(r.Y), C.double(r.Width), C.double(r.Height))
	}
	C.snetUpdateSSHDragRegions(window, (*C.double)(unsafe.Pointer(&flat[0])), C.int(len(rects)))
}

// macTrafficLightCenterY returns the vertical center of the zoom button in
// content-view points measured from the top edge, matching CSS coordinates.
func macTrafficLightCenterY(window unsafe.Pointer) float64 {
	if window == nil {
		return 0
	}
	return float64(C.snetTrafficLightCenterY(window))
}
