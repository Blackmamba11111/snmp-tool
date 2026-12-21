// Objective-C implementation of the native file panel. cgo compiles every .c
// file of this package with -x objective-c (see the CFLAGS in darwin.go), so the
// Cocoa and dispatch headers are available here.

#include <Cocoa/Cocoa.h>
#include <dispatch/dispatch.h>
#include <stdlib.h>
#include <string.h>

// Implemented in Go (pick_darwin.go).
void snmptoolPickDone(char *paths, int ok);

void snmptool_pick_async(const char *title, int multiple) {
  __block char *titleCopy = title ? strdup(title) : NULL;
  int multi = multiple;
  dispatch_async(dispatch_get_main_queue(), ^{
    @autoreleasepool {
      [NSApp activateIgnoringOtherApps:YES];

      NSOpenPanel *panel = [NSOpenPanel openPanel];
      [panel setCanChooseFiles:YES];
      [panel setCanChooseDirectories:NO];
      [panel setAllowsMultipleSelection:(multi ? YES : NO)];
      [panel setResolvesAliases:YES];
      [panel setMessage:@"选择 MIB 文件；如主模块依赖其他 MIB，请一并选中后一次导入。"];
      [panel setPrompt:@"导入"];
      if (titleCopy) {
        [panel setTitle:[NSString stringWithUTF8String:titleCopy]];
        free(titleCopy);
        titleCopy = NULL;
      }

      NSModalResponse response = [panel runModal];
      if (response != NSModalResponseOK) {
        snmptoolPickDone(NULL, 0);
        return;
      }
      NSMutableArray<NSString *> *paths = [NSMutableArray array];
      for (NSURL *url in [panel URLs]) {
        NSString *p = [url path];
        if (p) {
          [paths addObject:p];
        }
      }
      NSString *joined = [paths componentsJoinedByString:@"\n"];
      snmptoolPickDone(strdup([joined UTF8String]), 1);
    }
  });
}
