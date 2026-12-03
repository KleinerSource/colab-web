import SwiftUI
import UIKit
import XCTest
@testable import ColabManager

final class AppUpdateTests: XCTestCase {
    func testParseAppVersionFromTagNameAndBody() {
        let tagged = AppVersion.parse(tagName: "v0.7.0", releaseName: "Colab Manager v0.7.0", body: nil)
        XCTAssertEqual(tagged.rawVersion, "0.7.0")
        XCTAssertEqual(tagged.components, [0, 7, 0])
        XCTAssertNil(tagged.buildNumber)

        let ciBuild = AppVersion.parse(
            tagName: "v0.6.0-build.42",
            releaseName: "Colab Manager v0.6.0 (Build #42)",
            body: nil
        )
        XCTAssertEqual(ciBuild.rawVersion, "0.6.0")
        XCTAssertEqual(ciBuild.components, [0, 6, 0])
        XCTAssertEqual(ciBuild.buildNumber, 42)
        XCTAssertEqual(ciBuild.displayString, "v0.6.0 (Build #42)")

        let nameOnlyBuild = AppVersion.parse(
            tagName: "v0.6.0",
            releaseName: "Colab Manager v0.6.0 (Build #45)",
            body: nil
        )
        XCTAssertEqual(nameOnlyBuild.buildNumber, 45)

        let bodyBuild = AppVersion.parse(
            tagName: "v0.6.1",
            releaseName: "Colab Manager v0.6.1",
            body: "- **构建号 (Build)**: `48`"
        )
        XCTAssertEqual(bodyBuild.buildNumber, 48)
    }

    func testVersionComparisonIsNewer() {
        let local = AppVersion(rawVersion: "0.6.0", components: [0, 6, 0], buildNumber: 40)

        let higherMajor = AppVersion(rawVersion: "0.7.0", components: [0, 7, 0], buildNumber: 1)
        XCTAssertTrue(AppVersion.isNewer(higherMajor, than: local))

        let higherMajorNoBuild = AppVersion(rawVersion: "1.0.0", components: [1, 0, 0], buildNumber: nil)
        XCTAssertTrue(AppVersion.isNewer(higherMajorNoBuild, than: local))

        let sameVersionHigherBuild = AppVersion(rawVersion: "0.6.0", components: [0, 6, 0], buildNumber: 41)
        XCTAssertTrue(AppVersion.isNewer(sameVersionHigherBuild, than: local))

        let sameVersionSameBuild = AppVersion(rawVersion: "0.6.0", components: [0, 6, 0], buildNumber: 40)
        XCTAssertFalse(AppVersion.isNewer(sameVersionSameBuild, than: local))

        let sameVersionLowerBuild = AppVersion(rawVersion: "0.6.0", components: [0, 6, 0], buildNumber: 39)
        XCTAssertFalse(AppVersion.isNewer(sameVersionLowerBuild, than: local))

        let lowerVersionHigherBuild = AppVersion(rawVersion: "0.5.9", components: [0, 5, 9], buildNumber: 99)
        XCTAssertFalse(AppVersion.isNewer(lowerVersionHigherBuild, than: local))

        let sameVersionNoBuild = AppVersion(rawVersion: "0.6.0", components: [0, 6, 0], buildNumber: nil)
        XCTAssertFalse(AppVersion.isNewer(sameVersionNoBuild, than: local))
    }

    func testSelectLatestIPAReleaseAndExtractSHA256() throws {
        let sha = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
        let json = """
        [
          {
            "tag_name": "v0.6.1-build.50",
            "name": "Draft Build",
            "body": "draft",
            "draft": true,
            "prerelease": false,
            "assets": [
              {
                "name": "ColabManager-v0.6.1-unsigned.ipa",
                "size": 12345678,
                "browser_download_url": "https://github.com/KleinerSource/colab-web/releases/download/v0.6.1-build.50/ColabManager-v0.6.1-unsigned.ipa"
              }
            ]
          },
          {
            "tag_name": "v0.6.0-web",
            "name": "Web Only",
            "body": "no ipa asset",
            "draft": false,
            "prerelease": false,
            "assets": [
              {
                "name": "colab-web-linux-amd64.tar.gz",
                "size": 999999,
                "browser_download_url": "https://github.com/KleinerSource/colab-web/releases/download/v0.6.0-web/colab-web-linux-amd64.tar.gz"
              }
            ]
          },
          {
            "tag_name": "v0.7.0-build.55",
            "name": "Jasna Studio v0.7.0 (Build #55)",
            "body": "- **构建号 (Build)**: `55`\\n- **SHA256**: `\(sha)`",
            "draft": false,
            "prerelease": false,
            "published_at": "2026-12-03T00:30:00Z",
            "html_url": "https://github.com/KleinerSource/colab-web/releases/tag/v0.7.0-build.55",
            "assets": [
              {
                "name": "JasnaStudio-v0.7.0-unsigned.ipa.sha256",
                "size": 96,
                "browser_download_url": "https://github.com/KleinerSource/colab-web/releases/download/v0.7.0-build.55/JasnaStudio-v0.7.0-unsigned.ipa.sha256"
              },
              {
                "name": "JasnaStudio-v0.7.0-unsigned.ipa",
                "size": 8451200,
                "browser_download_url": "https://github.com/KleinerSource/colab-web/releases/download/v0.7.0-build.55/JasnaStudio-v0.7.0-unsigned.ipa"
              }
            ]
          },
          {
            "tag_name": "v0.6.0-build.42",
            "name": "Colab Manager v0.6.0 (Build #42)",
            "body": "- **构建号 (Build)**: `42`\\n- **SHA256**: `\(sha)`",
            "draft": false,
            "prerelease": false,
            "published_at": "2026-12-02T01:40:00Z",
            "html_url": "https://github.com/KleinerSource/colab-web/releases/tag/v0.6.0-build.42",
            "assets": [
              {
                "name": "ColabManager-v0.6.0-unsigned.ipa.sha256",
                "size": 96,
                "browser_download_url": "https://github.com/KleinerSource/colab-web/releases/download/v0.6.0-build.42/ColabManager-v0.6.0-unsigned.ipa.sha256"
              },
              {
                "name": "ColabManager-v0.6.0-unsigned.ipa",
                "size": 8451200,
                "browser_download_url": "https://github.com/KleinerSource/colab-web/releases/download/v0.6.0-build.42/ColabManager-v0.6.0-unsigned.ipa"
              }
            ]
          }
        ]
        """.data(using: .utf8)!

        let releases = try JSONDecoder().decode([GitHubReleaseDTO].self, from: json)
        let selected = AppUpdateRelease.selectLatestIPARelease(from: releases)
        XCTAssertNotNil(selected)
        XCTAssertEqual(selected?.tagName, "v0.7.0-build.55")
        XCTAssertEqual(selected?.version.buildNumber, 55)
        XCTAssertEqual(selected?.ipaAssetName, "JasnaStudio-v0.7.0-unsigned.ipa")
        XCTAssertEqual(selected?.ipaSizeBytes, 8451200)
        XCTAssertEqual(selected?.sha256, sha)
    }

    func testTrollStoreURLBuilderAndMirrorPrefix() {
        let rawIPA = "https://github.com/KleinerSource/colab-web/releases/download/v0.6.0-build.42/ColabManager-v0.6.0-unsigned.ipa?token=a&b=1"

        XCTAssertEqual(TrollStoreURLBuilder.applyMirrorPrefix("", to: rawIPA), rawIPA)
        XCTAssertEqual(
            TrollStoreURLBuilder.applyMirrorPrefix("gh-proxy.com", to: rawIPA),
            "https://gh-proxy.com/" + rawIPA
        )
        XCTAssertEqual(
            TrollStoreURLBuilder.applyMirrorPrefix("https://mirror.example.com/", to: rawIPA),
            "https://mirror.example.com/" + rawIPA
        )

        let installURL = TrollStoreURLBuilder.installURL(for: rawIPA)
        XCTAssertNotNil(installURL)
        XCTAssertEqual(installURL?.scheme, "apple-magnifier")
        XCTAssertEqual(installURL?.host, "install")
        let comps = URLComponents(url: installURL!, resolvingAgainstBaseURL: false)
        XCTAssertEqual(comps?.queryItems?.first(where: { $0.name == "url" })?.value, rawIPA)
        XCTAssertTrue(installURL?.absoluteString.contains("https%3A%2F%2F") == true)
        XCTAssertTrue(installURL?.absoluteString.contains("%26b%3D1") == true)

        XCTAssertNil(TrollStoreURLBuilder.installURL(for: "ftp://example.com/app.ipa"))
        XCTAssertEqual(TrollStoreURLBuilder.normalizeRepo("https://github.com/foo/bar/"), "foo/bar")
        XCTAssertEqual(TrollStoreURLBuilder.normalizeRepo("invalid"), AppUpdateService.defaultRepo)
    }

    @MainActor
    func testFlowLayoutAndUpdateViewsRenderWithoutOverflow() {
        let flow = FlowLayout(horizontalSpacing: 6, verticalSpacing: 5) {
            StatusBadge(text: "v0.7.1-build.42", color: .indigo, icon: "tag", compact: true)
            StatusBadge(text: "4.8 MB", color: .secondary, icon: "doc.zipper", compact: true)
            StatusBadge(text: "12-03 13:25", color: .secondary, icon: "calendar", compact: true)
        }
        let flowHost = UIHostingController(rootView: flow)
        for proposed in [
            CGSize.zero,
            CGSize(width: 390, height: 844),
            UIView.layoutFittingExpandedSize
        ] {
            let fitted = flowHost.sizeThatFits(in: proposed)
            XCTAssertTrue(fitted.width.isFinite && fitted.width < 10_000, "FlowLayout returned non-finite/huge width: \(fitted.width)")
            XCTAssertTrue(fitted.height.isFinite && fitted.height < 10_000, "FlowLayout returned non-finite/huge height: \(fitted.height)")
        }

        let store = AppStore()
        let release = AppUpdateRelease(
            tagName: "v0.7.1-build.42",
            name: "Jasna Studio v0.7.1 (Build #42)",
            version: AppVersion(rawVersion: "0.7.1", components: [0, 7, 1], buildNumber: 42),
            body: "## Jasna Studio iOS (Unsigned IPA)\n- **构建号 (Build)**: `42`",
            publishedAt: "2026-12-03T05:25:59Z",
            htmlURL: "https://github.com/KleinerSource/colab-web/releases/tag/v0.7.1-build.42",
            ipaAssetName: "JasnaStudio-v0.7.1-unsigned.ipa",
            ipaDownloadURL: "https://github.com/KleinerSource/colab-web/releases/download/v0.7.1-build.42/JasnaStudio-v0.7.1-unsigned.ipa",
            ipaSizeBytes: 5_067_921,
            sha256: "8dc2312c2762aab317e95b068902fc4d546196cad5219c5ad05d2810670289ca"
        )
        store.availableUpdate = release
        store.latestCheckedRelease = release

        let sheetHost = UIHostingController(rootView: AppUpdateSheet().environmentObject(store))
        sheetHost.view.frame = CGRect(x: 0, y: 0, width: 390, height: 844)
        let sheetSize = sheetHost.sizeThatFits(in: CGSize(width: 390, height: 844))
        XCTAssertTrue(sheetSize.width.isFinite && sheetSize.width < 10_000)
        XCTAssertTrue(sheetSize.height.isFinite && sheetSize.height < 10_000)
        sheetHost.view.setNeedsLayout()
        sheetHost.view.layoutIfNeeded()

        let scopeHost = UIHostingController(rootView: ClusterScopeBar(showAccountBalance: true).environmentObject(store))
        let scopeZero = scopeHost.sizeThatFits(in: .zero)
        let scopePhone = scopeHost.sizeThatFits(in: CGSize(width: 390, height: 844))
        XCTAssertTrue(scopeZero.width.isFinite && scopeZero.width < 10_000)
        XCTAssertTrue(scopePhone.width.isFinite && scopePhone.width < 10_000)
        scopeHost.view.frame = CGRect(x: 0, y: 0, width: 390, height: 200)
        scopeHost.view.setNeedsLayout()
        scopeHost.view.layoutIfNeeded()

        let dashHost = UIHostingController(rootView: DashboardView().environmentObject(store))
        dashHost.view.frame = CGRect(x: 0, y: 0, width: 390, height: 844)
        dashHost.view.setNeedsLayout()
        dashHost.view.layoutIfNeeded()

        let termHost = UIHostingController(rootView: TerminalContainerView().environmentObject(store))
        termHost.overrideUserInterfaceStyle = .light
        termHost.view.frame = CGRect(x: 0, y: 0, width: 390, height: 844)
        termHost.view.setNeedsLayout()
        termHost.view.layoutIfNeeded()
    }
}
