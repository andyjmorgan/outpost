// Compiled by smoke-sparkle.sh into a temporary bundle with automatic checks off. Exercises
// the actual bridge on Cocoa's main thread without contacting the production update feed.
#import <Cocoa/Cocoa.h>
#import <Sparkle/Sparkle.h>
#include <assert.h>

void outpostSparkleStart(void);

int main(void) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        NSApp.mainMenu = [[[NSMenu alloc] init] autorelease];
        NSMenuItem *appItem = [[[NSMenuItem alloc] init] autorelease];
        appItem.submenu = [[[NSMenu alloc] initWithTitle:@"Outpost"] autorelease];
        [NSApp.mainMenu addItem:appItem];
        outpostSparkleStart();
        // Startup dispatches to the main queue, just as it does from Wails.
        [[NSRunLoop mainRunLoop] runUntilDate:[NSDate dateWithTimeIntervalSinceNow:0.1]];
        NSMenuItem *check = [appItem.submenu itemWithTitle:@"Check for Updates…"];
        assert(check != nil);
        SPUStandardUpdaterController *controller = check.target;
        assert(controller.updater.canCheckForUpdates);
        assert(!controller.updater.automaticallyChecksForUpdates);
        assert([controller.updater.feedURL.absoluteString isEqualToString:
            [NSBundle.mainBundle objectForInfoDictionaryKey:@"SUFeedURL"]]);
        assert([check.target validateMenuItem:check]);
        NSLog(@"Sparkle started; the native update menu and bundled feed are ready");
    }
    return 0;
}
