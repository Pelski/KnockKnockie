import AVFoundation
import SwiftUI
import UIKit

/// The camera, full screen, until it reads a QR code.
struct ScannerScreen: View {
    var onCode: (String) -> Void
    var onCancel: () -> Void
    @State private var access = Access.checking

    private enum Access { case checking, allowed, denied, unavailable }

    var body: some View {
        ZStack(alignment: .top) {
            Color.black.ignoresSafeArea()
            switch access {
            case .checking:
                ProgressView().tint(.white).frame(maxWidth: .infinity, maxHeight: .infinity)
            case .allowed:
                ScannerView(onCode: onCode)
                    .ignoresSafeArea()
                    .overlay {
                        Image(systemName: "viewfinder")
                            .resizable()
                            .fontWeight(.ultraLight)
                            .foregroundStyle(.white)
                            .frame(width: 280, height: 280)
                            .accessibilityHidden(true)
                    }
                Text("Point the camera at the code on your server")
                    .font(.subheadline)
                    .foregroundStyle(.white)
                    .padding()
                    .background(.regularMaterial, in: .capsule)
                    .padding(.top, 72)
                    .accessibilityAddTraits(.isHeader)
            case .denied:
                message(String(localized: "Camera access is off"), detail: String(localized: "Allow it in Settings, or type the server and code instead."), showsSettings: true)
            case .unavailable:
                message(String(localized: "No camera here"), detail: String(localized: "Type the server and code instead."), showsSettings: false)
            }
            HStack {
                Spacer()
                Button(role: .cancel, action: onCancel) {
                    Label("Close", systemImage: "xmark").labelStyle(.iconOnly)
                }
                .buttonStyle(.bordered)
                .buttonBorderShape(.circle)
                .controlSize(.large)
            }
            .scenePadding()
        }
        .preferredColorScheme(.dark)
        .task { access = await Self.resolve() }
    }

    private func message(_ title: String, detail: String, showsSettings: Bool) -> some View {
        VStack(spacing: 12) {
            Image(systemName: "camera").font(.largeTitle).foregroundStyle(.secondary)
            Text(title).font(.headline)
            Text(detail).font(.subheadline).foregroundStyle(.secondary).multilineTextAlignment(.center)
            if showsSettings {
                Button("Open Settings") {
                    if let url = URL(string: UIApplication.openSettingsURLString) { UIApplication.shared.open(url) }
                }
                .buttonStyle(.borderedProminent)
            }
        }
        .padding()
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    private static func resolve() async -> Access {
        guard AVCaptureDevice.default(for: .video) != nil else { return .unavailable }
        switch AVCaptureDevice.authorizationStatus(for: .video) {
        case .authorized: return .allowed
        case .notDetermined: return await AVCaptureDevice.requestAccess(for: .video) ? .allowed : .denied
        default: return .denied
        }
    }
}

private struct ScannerView: UIViewControllerRepresentable {
    var onCode: (String) -> Void

    func makeUIViewController(context: Context) -> ScannerController {
        let controller = ScannerController()
        controller.onCode = onCode
        return controller
    }

    func updateUIViewController(_ controller: ScannerController, context: Context) {
        controller.onCode = onCode
    }
}

private final class ScannerController: UIViewController, AVCaptureMetadataOutputObjectsDelegate {
    var onCode: ((String) -> Void)?
    private let session = AVCaptureSession()
    private let sessionQueue = DispatchQueue(label: "knockie.scanner")
    private var preview: AVCaptureVideoPreviewLayer?
    private var isDone = false

    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = .black
        guard let device = AVCaptureDevice.default(for: .video), let input = try? AVCaptureDeviceInput(device: device), session.canAddInput(input) else { return }
        session.addInput(input)
        let output = AVCaptureMetadataOutput()
        guard session.canAddOutput(output) else { return }
        session.addOutput(output)
        output.setMetadataObjectsDelegate(self, queue: .main)
        output.metadataObjectTypes = [.qr]
        let layer = AVCaptureVideoPreviewLayer(session: session)
        layer.videoGravity = .resizeAspectFill
        view.layer.addSublayer(layer)
        preview = layer
    }

    override func viewDidLayoutSubviews() {
        super.viewDidLayoutSubviews()
        preview?.frame = view.bounds
    }

    override func viewDidAppear(_ animated: Bool) {
        super.viewDidAppear(animated)
        nonisolated(unsafe) let session = session
        sessionQueue.async { if !session.isRunning { session.startRunning() } }
    }

    override func viewWillDisappear(_ animated: Bool) {
        super.viewWillDisappear(animated)
        nonisolated(unsafe) let session = session
        sessionQueue.async { if session.isRunning { session.stopRunning() } }
    }

    nonisolated func metadataOutput(_ output: AVCaptureMetadataOutput, didOutput objects: [AVMetadataObject], from connection: AVCaptureConnection) {
        guard let text = (objects.first as? AVMetadataMachineReadableCodeObject)?.stringValue else { return }
        MainActor.assumeIsolated {
            guard !isDone else { return }
            isDone = true
            onCode?(text)
        }
    }
}
