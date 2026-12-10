//go:build darwin && sparkle

#import <Cocoa/Cocoa.h>
#import <Sparkle/Sparkle.h>

// Retained for the life of the app. No Wails bindings or web endpoints expose this controller.
static SPUStandardUpdaterController *controller;

void outpostSparkleStart(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (controller != nil) return;
        controller = [[SPUStandardUpdaterController alloc]
            initWithStartingUpdater:YES updaterDelegate:nil userDriverDelegate:nil];

        // Sparkle validates this native menu item itself, including while an update is running.
        NSMenu *appMenu = NSApp.mainMenu.itemArray.firstObject.submenu;
        if (appMenu != nil) {
            NSMenuItem *item = [[NSMenuItem alloc] initWithTitle:@"Check for Updates…"
                action:@selector(checkForUpdates:) keyEquivalent:@""];
            item.target = controller;
            [appMenu insertItem:item atIndex:MIN(1, appMenu.numberOfItems)];
            [item release];
        }
    });
}

void outpostSparkleCheck(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (controller.updater.canCheckForUpdates) {
            [controller checkForUpdates:nil];
        }
    });
}
