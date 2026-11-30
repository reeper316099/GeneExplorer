// Prints the number of milliseconds (since this helper started) until an on-screen window owned by
// one of the given PIDs appears, or "timeout".
import CoreGraphics
import Foundation

let pids = Set(CommandLine.arguments.dropFirst().compactMap { Int32($0) })
let start = Date()
while Date().timeIntervalSince(start) < 30 {
    let list = CGWindowListCopyWindowInfo([.optionOnScreenOnly], kCGNullWindowID) as? [[String: Any]] ?? []
    for w in list {
        if let pid = w[kCGWindowOwnerPID as String] as? Int32, pids.contains(pid),
           let layer = w[kCGWindowLayer as String] as? Int, layer == 0,
           let b = w[kCGWindowBounds as String] as? [String: Double], (b["Width"] ?? 0) > 400 {
            print(Int(Date().timeIntervalSince(start) * 1000))
            exit(0)
        }
    }
    usleep(5000)
}
print("timeout")
