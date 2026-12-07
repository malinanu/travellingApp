import Social
import UIKit
import UniformTypeIdentifiers

class ShareViewController: SLComposeServiceViewController {
    private let appGroupId = "group.com.spotto.spotto"
    private let sharedKey = "ShareKey"

    override func isContentValid() -> Bool { true }

    override func viewDidAppear(_ animated: Bool) {
        super.viewDidAppear(animated)
        handleIncoming()
    }

    private func handleIncoming() {
        guard let item = extensionContext?.inputItems.first as? NSExtensionItem,
              let attachments = item.attachments else {
            finish()
            return
        }

        let urlType = UTType.url.identifier
        let textType = UTType.plainText.identifier

        for provider in attachments {
            if provider.hasItemConformingToTypeIdentifier(urlType) {
                provider.loadItem(forTypeIdentifier: urlType, options: nil) { [weak self] data, _ in
                    if let url = data as? URL {
                        self?.saveAndOpen(url.absoluteString, type: 3)
                    } else {
                        self?.finish()
                    }
                }
                return
            }
            if provider.hasItemConformingToTypeIdentifier(textType) {
                provider.loadItem(forTypeIdentifier: textType, options: nil) { [weak self] data, _ in
                    if let text = data as? String {
                        self?.saveAndOpen(text, type: 1)
                    } else {
                        self?.finish()
                    }
                }
                return
            }
        }
        finish()
    }

    private func saveAndOpen(_ value: String, type: Int) {
        let payload: [[String: Any]] = [["path": value, "type": type]]
        if let encoded = try? JSONSerialization.data(withJSONObject: payload),
           let defaults = UserDefaults(suiteName: appGroupId) {
            defaults.set(encoded, forKey: sharedKey)
            defaults.synchronize()
        }
        DispatchQueue.main.async { [weak self] in
            if let url = URL(string: "ShareMedia-com.spotto.spotto://dataUrl=ShareKey") {
                var responder: UIResponder? = self
                while responder != nil {
                    if let application = responder as? UIApplication {
                        application.open(url, options: [:], completionHandler: nil)
                        break
                    }
                    responder = responder?.next
                }
            }
            self?.finish()
        }
    }

    private func finish() {
        DispatchQueue.main.async { [weak self] in
            self?.extensionContext?.completeRequest(returningItems: [], completionHandler: nil)
        }
    }
}
