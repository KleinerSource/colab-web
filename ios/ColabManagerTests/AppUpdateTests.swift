import XCTest
@testable import ColabManager

final class AppUpdateTests: XCTestCase {
    func testParseAppVersionAndComparison() {
        let tagged = AppVersion.parse(tagName: "v0.7.0", releaseName: "Colab Manager v0.7.0", body: nil)
        XCTAssertEqual(tagged.rawVersion, "0.7.0")
        XCTAssertEqual(tagged.components, [0, 7, 0])
        XCTAssertNil(tagged.buildNumber)

        let ciBuild = AppVersion.parse(
            tagName: "v0.6.0-build.42",
            releaseName: "Colab Manager v0.6.0 (Build #42)",
            body: nil
        )
        XCTAssertEqual(ciBuild.buildNumber, 42)
        XCTAssertEqual(ciBuild.displayString, "v0.6.0 (Build #42)")

        let local = AppVersion(rawVersion: "0.6.0", components: [0, 6, 0], buildNumber: 40)
        XCTAssertTrue(AppVersion.isNewer(AppVersion(rawVersion: "0.7.0", components: [0, 7, 0], buildNumber: 1), than: local))
        XCTAssertTrue(AppVersion.isNewer(AppVersion(rawVersion: "0.6.0", components: [0, 6, 0], buildNumber: 41), than: local))
        XCTAssertFalse(AppVersion.isNewer(AppVersion(rawVersion: "0.6.0", components: [0, 6, 0], buildNumber: 40), than: local))
        XCTAssertFalse(AppVersion.isNewer(AppVersion(rawVersion: "0.5.9", components: [0, 5, 9], buildNumber: 99), than: local))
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
                "name": "JasnaStudio-v0.7.0-unsigned.ipa",
                "size": 8451200,
                "browser_download_url": "https://github.com/KleinerSource/colab-web/releases/download/v0.7.0-build.55/JasnaStudio-v0.7.0-unsigned.ipa"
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
        XCTAssertEqual(selected?.sha256, sha)
    }

    func testTrollStoreURLBuilderAndMirrorPrefix() {
        let rawIPA = "https://github.com/KleinerSource/colab-web/releases/download/v0.6.0-build.42/ColabManager-v0.6.0-unsigned.ipa?token=a&b=1"
        XCTAssertEqual(TrollStoreURLBuilder.applyMirrorPrefix("", to: rawIPA), rawIPA)
        XCTAssertEqual(TrollStoreURLBuilder.applyMirrorPrefix("gh-proxy.com", to: rawIPA), "https://gh-proxy.com/" + rawIPA)

        let installURL = TrollStoreURLBuilder.installURL(for: rawIPA)
        XCTAssertEqual(installURL?.scheme, "apple-magnifier")
        XCTAssertEqual(installURL?.host, "install")
        let comps = URLComponents(url: installURL!, resolvingAgainstBaseURL: false)
        XCTAssertEqual(comps?.queryItems?.first(where: { $0.name == "url" })?.value, rawIPA)
        XCTAssertNil(TrollStoreURLBuilder.installURL(for: "ftp://example.com/app.ipa"))
        XCTAssertEqual(TrollStoreURLBuilder.normalizeRepo("https://github.com/foo/bar/"), "foo/bar")
    }

    func testParseReleaseNotesStructuredAndCompareFallback() {
        let legacyBody = """
        ## Jasna Studio iOS (Unsigned IPA)

        - **最低兼容版本**: iOS 16.0
        - **构建号 (Build)**: `41`
        - **SHA256**: `e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855`

        > 未签名 `.ipa` 可使用 TrollStore 安装。

        **Full Changelog**: https://github.com/KleinerSource/colab-web/compare/v0.8.3-build.40...v0.8.3-build.41
        """
        let legacyParsed = AppUpdateNotesParser.parse(body: legacyBody)
        XCTAssertTrue(legacyParsed.sections.isEmpty)
        XCTAssertEqual(legacyParsed.compareBase, "v0.8.3-build.40")
        XCTAssertEqual(legacyParsed.compareHead, "v0.8.3-build.41")
        XCTAssertNotNil(legacyParsed.compareURL)

        let structuredBody = """
        ## Jasna Studio iOS

        ### 更新内容

        - 修复长按队列菜单丢失的问题
        - 优化阶段进度条展示 ([`JasnaTaskCenterComponents.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterComponents.swift))

        ### 构建信息

        - **构建号 (Build)**: `42`
        - **SHA256**: `e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855`
        """
        let structuredParsed = AppUpdateNotesParser.parse(body: structuredBody)
        XCTAssertEqual(structuredParsed.sections.count, 1)
        XCTAssertEqual(structuredParsed.sections.first?.title, "更新内容")
        XCTAssertEqual(structuredParsed.sections.first?.items.count, 2)
        XCTAssertEqual(
            structuredParsed.sections.first?.items.last,
            "优化阶段进度条展示 (`JasnaTaskCenterComponents.swift`)"
        )
    }
}
