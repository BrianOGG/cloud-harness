import Foundation
import ImageIO
import UniformTypeIdentifiers
import UIKit

struct Attachment: Identifiable {
    let id: UUID
    let name: String
    let path: String?
    let data: Data?
    let thumbnail: UIImage?

    var isImage: Bool { path == nil }
    static let chunkSize = 512 * 1024
    static let mebibyte = 1024 * 1024

    init(reference: String) {
        id = UUID()
        name = reference.split(separator: "/").last.map(String.init) ?? reference
        path = reference
        data = nil
        thumbnail = nil
    }

    init(file: String, data: Data) throws {
        guard !file.isEmpty, !file.contains(where: { "/\\\r\n".contains($0) }),
              file != ".", file != ".." else { throw CloudError("文件名无效，请重命名后重试。") }
        guard data.count <= 20 * Self.mebibyte else { throw CloudError("单个文件最多 20 MiB。") }
        id = UUID()
        name = file
        path = "Uploads/\(id.uuidString)/\(file)"
        self.data = data
        thumbnail = nil
    }

    static func read(_ url: URL) async throws -> Attachment {
        let access = url.startAccessingSecurityScopedResource()
        defer { if access { url.stopAccessingSecurityScopedResource() } }
        let info = try url.resourceValues(forKeys: [.fileSizeKey, .isRegularFileKey])
        guard info.isRegularFile == true, let size = info.fileSize, size <= 20 * mebibyte else {
            throw CloudError("请选择不超过 20 MiB 的普通文件。")
        }
        let bytes = try Data(contentsOf: url)
        if UTType(filenameExtension: url.pathExtension)?.conforms(to: .image) == true,
           url.pathExtension.lowercased() != "svg" {
            return try await photo(bytes, name: url.lastPathComponent)
        }
        return try Attachment(file: url.lastPathComponent, data: bytes)
    }

    private init(photo: Data, name: String, thumbnail: CGImage) {
        id = UUID()
        self.name = name
        self.data = photo
        self.thumbnail = UIImage(cgImage: thumbnail)
        path = nil
    }

    static func photo(_ bytes: Data, name: String = "照片") async throws -> Attachment {
        guard let source = CGImageSourceCreateWithData(bytes as CFData, nil),
              let identifier = CGImageSourceGetType(source), let type = UTType(identifier as String) else {
            throw CloudError("无法读取图片，请重新选择。")
        }
        func scaled(_ pixels: Int) throws -> CGImage {
            let options: [CFString: Any] = [
                kCGImageSourceCreateThumbnailFromImageAlways: true,
                kCGImageSourceCreateThumbnailWithTransform: true,
                kCGImageSourceThumbnailMaxPixelSize: pixels
            ]
            guard let image = CGImageSourceCreateThumbnailAtIndex(source, 0, options as CFDictionary) else {
                throw CloudError("无法解析图片。")
            }
            return image
        }
        var image = bytes
        if ![UTType.jpeg, .png, .webP, .gif].contains(type) {
            guard let jpeg = UIImage(cgImage: try scaled(4096)).jpegData(compressionQuality: 0.9) else {
                throw CloudError("图片转换失败。")
            }
            image = jpeg
        }
        guard image.count <= 10 * mebibyte else { throw CloudError("单张图片最多 10 MiB。") }
        return Attachment(photo: image, name: name, thumbnail: try scaled(112))
    }

    static func validate(_ items: [Attachment]) throws {
        let images = items.filter(\.isImage)
        let paths = items.compactMap(\.path)
        guard paths.count <= 10, images.count <= 10 else {
            throw CloudError("每轮最多附加 10 个文件和 10 张图片。")
        }
        guard Set(paths).count == paths.count else { throw CloudError("该文件已在消息中。") }
        guard images.reduce(0, { $0 + ($1.data?.count ?? 0) }) <= 20 * mebibyte else {
            throw CloudError("每轮图片合计最多 20 MiB。")
        }
    }
}

struct TurnRequest: Encodable {
    let message: String
    var modelId: String?
    var reasoningEffort: String?
    var approvalMode: String?
    var plan: Bool?
    var planRunId: String?
    var skill: String?
    var files: [String] = []
    var imageIds: [String] = []
}

extension CloudAPI {
    private struct FileChunk: Encodable {
        let sessionId: String
        let path: String
        let offset: Int
        let totalSize: Int
        let data: Data
        let atomic = true
        let writeId: String
    }

    private struct PhotoChunk: Encodable {
        let id: String?
        let size: Int
        let offset: Int
        let data: Data
    }

    func send(_ turn: TurnRequest, session: String, attachments: [Attachment],
              progress: @MainActor (Double) -> Void) async throws {
        struct Receipt: Decodable { let id: String }
        try Attachment.validate(attachments)
        var request = turn
        request.files = attachments.compactMap(\.path)
        let images = "sessions/\(session)/images"
        let total = attachments.reduce(0) { $0 + ($1.data?.count ?? 0) }
        var sent = 0
        do {
            for item in attachments {
                guard let bytes = item.data else { continue }
                var photoId: String?
                var offset = 0
                repeat {
                    try Task.checkCancellation()
                    let end = min(offset + Attachment.chunkSize, bytes.count)
                    let chunk = bytes.subdata(in: offset..<end)
                    if let path = item.path {
                        let body = FileChunk(sessionId: session, path: path, offset: offset,
                                             totalSize: bytes.count, data: chunk, writeId: item.id.uuidString)
                        _ = try await write("POST", "workspace-files/upload", body: body)
                    } else {
                        let body = PhotoChunk(id: photoId, size: bytes.count, offset: offset, data: chunk)
                        let result: Receipt = try await post(images, body: body)
                        if photoId == nil { request.imageIds.append(result.id) }
                        photoId = result.id
                    }
                    offset = end
                    sent += chunk.count
                    await progress(Double(sent) / Double(max(1, total)))
                } while offset < bytes.count
            }
            _ = try await write("POST", "sessions/\(session)/runs", body: request,
                                query: [URLQueryItem(name: "wait", value: "0")])
        } catch {
            for id in request.imageIds { try? await action("DELETE", "\(images)/\(id)") }
            throw error
        }
    }
}
