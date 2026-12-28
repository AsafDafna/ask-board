import Foundation
import Network

let notAllowed = "macOS does not allow this app's notifications; turn them on in System Settings > Notifications"

struct Failure: LocalizedError {
    let errorDescription: String?
}

enum StreamEvent {
    case connected
    case alert(Data)
}

func alertStream(socket: String, key: String) -> AsyncThrowingStream<StreamEvent, Error> {
    AsyncThrowingStream { continuation in
        // NWConnection crashes on a longer path.
        guard socket.utf8.count <= 103 else {
            continuation.finish(throwing: Failure(errorDescription: "the socket path is over 103 bytes: \(socket)"))
            return
        }
        let connection = NWConnection(to: .unix(path: socket), using: .tcp)
        continuation.onTermination = { _ in connection.cancel() }
        connection.stateUpdateHandler = { state in
            switch state {
            // With no server, the connection waits without end and does not fail.
            case .waiting(let error), .failed(let error):
                continuation.finish(throwing: Failure(errorDescription: "cannot reach the server: \(error)"))
            default:
                break
            }
        }
        connection.start(queue: DispatchQueue(label: "alert-stream"))
        // HTTP/1.0 keeps the answer free of chunk sizes.
        let request = "GET /api/agent/mac-alerts HTTP/1.0\r\nHost: ask-board\r\nAuthorization: Bearer \(key)\r\n\r\n"
        connection.send(content: Data(request.utf8), completion: .contentProcessed { _ in })
        receive(from: connection, into: continuation, rest: Data(), sawStatus: false)
    }
}

private func receive(
    from connection: NWConnection,
    into continuation: AsyncThrowingStream<StreamEvent, Error>.Continuation,
    rest: Data,
    sawStatus: Bool
) {
    connection.receive(minimumIncompleteLength: 1, maximumLength: 65536) { data, _, isComplete, error in
        // Split on \n only: Swift's own line splitting also splits at U+0085, which Go's JSON leaves unescaped.
        var lines = (rest + (data ?? Data())).split(separator: UInt8(ascii: "\n"), omittingEmptySubsequences: false)
        let rest = Data(lines.removeLast())
        var sawStatus = sawStatus
        for line in lines {
            if !sawStatus {
                sawStatus = true
                let status = String(decoding: line, as: UTF8.self).split(separator: " ").dropFirst().first ?? "nothing"
                guard status == "200" else {
                    continuation.finish(throwing: Failure(errorDescription: "the server answered \(status)"))
                    return
                }
            } else if line.elementsEqual(Data(": ok".utf8)) {
                continuation.yield(.connected)
            } else if line.starts(with: Data("data: ".utf8)) {
                continuation.yield(.alert(Data(line.dropFirst(6))))
            }
        }
        if let error {
            continuation.finish(throwing: error)
        } else if isComplete {
            continuation.finish()
        } else {
            receive(from: connection, into: continuation, rest: rest, sawStatus: sawStatus)
        }
    }
}
