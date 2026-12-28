import AppKit
import UserNotifications

let fallbackBundleID = "com.t3tools.t3code"

struct Alert: Decodable {
    let title: String
    let body: String
    let link: String
}

func log(_ text: String) {
    FileHandle.standardError.write(Data("\(Date.now.ISO8601Format()) \(text)\n".utf8))
}

func argument(_ flag: String) -> String? {
    let args = CommandLine.arguments
    guard let i = args.firstIndex(of: flag), i + 1 < args.count else { return nil }
    return args[i + 1]
}

func readKey(_ path: String) throws -> String {
    let key = try String(contentsOfFile: path, encoding: .utf8).trimmingCharacters(in: .whitespacesAndNewlines)
    guard !key.isEmpty else { throw Failure(errorDescription: "the key file \(path) is empty") }
    return key
}

func show(_ alert: Alert) async throws {
    let content = UNMutableNotificationContent()
    content.title = alert.title
    content.body = alert.body
    content.sound = .default
    content.userInfo = ["link": alert.link]
    let request = UNNotificationRequest(identifier: UUID().uuidString, content: content, trigger: nil)
    try await UNUserNotificationCenter.current().add(request)
}

func showAlert(_ json: Data) async throws {
    let alert = try JSONDecoder().decode(Alert.self, from: json)
    do {
        try await show(alert)
    } catch {
        throw Failure(errorDescription: "cannot show the alert \"\(alert.title)\": \(error.localizedDescription)")
    }
}

func listen(to socket: String, keyPath: String) async {
    var lastProblem = ""
    while true {
        var problem = "the alert stream ended"
        do {
            // The server counts a connected helper as one that shows alerts, and then the iPhone can stay silent.
            if await UNUserNotificationCenter.current().notificationSettings().authorizationStatus != .authorized {
                throw Failure(errorDescription: notAllowed)
            }
            for try await event in alertStream(socket: socket, key: try readKey(keyPath)) {
                switch event {
                case .connected:
                    log("connected to \(socket)")
                    lastProblem = ""
                case .alert(let json):
                    try await showAlert(json)
                }
            }
        } catch {
            problem = error.localizedDescription
        }
        if problem != lastProblem {
            log("not connected: \(problem) (trying again every 5 seconds)")
            lastProblem = problem
        }
        try? await Task.sleep(for: .seconds(5))
    }
}

@MainActor
func openLink(_ link: String) {
    // The server sends only t3code://threads links. Anything else, such as a file, must not open.
    if let url = URL(string: link), url.scheme == "t3code", url.host() == "threads", NSWorkspace.shared.open(url) {
        return
    }
    guard let t3 = NSWorkspace.shared.urlForApplication(withBundleIdentifier: fallbackBundleID) else {
        log("cannot open \"\(link)\" and cannot find the app \(fallbackBundleID)")
        return
    }
    NSWorkspace.shared.openApplication(at: t3, configuration: NSWorkspace.OpenConfiguration(), completionHandler: nil)
}

final class ClickHandler: NSObject, UNUserNotificationCenterDelegate {
    func userNotificationCenter(
        _ center: UNUserNotificationCenter,
        willPresent notification: UNNotification,
        withCompletionHandler completionHandler: @escaping (UNNotificationPresentationOptions) -> Void
    ) {
        completionHandler([.banner, .sound])
    }

    func userNotificationCenter(
        _ center: UNUserNotificationCenter,
        didReceive response: UNNotificationResponse,
        withCompletionHandler completionHandler: @escaping () -> Void
    ) {
        let link = response.notification.request.content.userInfo["link"] as? String ?? ""
        Task { @MainActor in openLink(link) }
        completionHandler()
    }
}

let app = NSApplication.shared
app.setActivationPolicy(.accessory)
// Set before run(): a click on an alert can be what starts the helper, and macOS hands that click to this delegate.
let clickHandler = ClickHandler()
UNUserNotificationCenter.current().delegate = clickHandler

Task {
    do {
        let allowed = try await UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound])
        if !allowed {
            log(notAllowed)
        }
    } catch {
        log("cannot ask for notification permission: \(error.localizedDescription)")
    }
}

// macOS starts the helper with no arguments when a click on an alert opens it; then it handles that click and quits,
// so it does not stay next to the copy that launchd keeps running.
if let socket = argument("--socket"), let keyPath = argument("--key-file") {
    Task { await listen(to: socket, keyPath: keyPath) }
} else {
    log("no --socket or --key-file: opening the clicked alert, then quitting")
    DispatchQueue.main.asyncAfter(deadline: .now() + 10) { app.terminate(nil) }
}

app.run()
