import Catalog
import Foundation

let title = "東京\0🌙"
let item = Item(key: [3, 4], count: -5, data: Data())
let group = Group(title: title, items: samples() + [item])
let result = try update([group], -1)
precondition(result.count == 2 && result[0].title == title)
let items = result[0].items
precondition(items.count == 2)
precondition(items[0].key == [0, 65535] && items[0].count == 6 && items[0].data == Data([0, 128, 255]))
precondition(items[1].key == [3, 4] && items[1].count == -6 && items[1].data.isEmpty)
precondition(result[1].title == "空" && result[1].items.isEmpty)
precondition(group.items[0].count == 7)

let invalid = Group(title: title, items: [Item(key: [1], count: 0, data: Data())])
precondition((try? update([invalid], 0)) == nil)
do {
    _ = try update([], 0)
    fatalError("accepted an empty catalog")
} catch {
    precondition(error.localizedDescription == "missing groups")
}

let context = GoContext()
try check(context)
context.cancel()
do {
    try check(context)
    fatalError("accepted a cancelled context")
} catch is CancellationError {}

try await withThrowingTaskGroup(of: Void.self) { tasks in
    for delta in 0..<32 {
        tasks.addTask {
            let groups = try await fetch([group], delta)
            precondition(groups[0].title == title && groups[0].items[1].count == -5 + delta)
        }
    }
    try await tasks.waitForAll()
}
do {
    _ = try await fetch([], 0)
    fatalError("accepted an empty catalog")
} catch let error as CatalogError {
    precondition(error.message == "missing groups")
}
do {
    _ = try await fetch([invalid], 0)
    fatalError("accepted an invalid key")
} catch let error as CatalogError {
    precondition(error.message == "expected 2 elements")
}

func awaitBlockedCall() async {
    let deadline = ContinuousClock.now + .seconds(5)
    while !waiting() {
        precondition(ContinuousClock.now < deadline, "Go never started waiting")
        await Task.yield()
    }
}

func verifyCancellation(_ call: @escaping @Sendable () async throws -> Void) async throws {
    let request = Task { try await call() }
    await awaitBlockedCall()
    request.cancel()
    do {
        try await request.value
        fatalError("ignored task cancellation")
    } catch is CancellationError {}
    precondition(!waiting())
}

try await verifyCancellation(Catalog.wait)

struct TitleFormatter: Catalog.Formatter {
    let notifications: DispatchSemaphore

    func format(_ group: Group) throws -> String {
        guard !group.title.isEmpty else {
            throw NSError(domain: "catalog", code: 1, userInfo: [NSLocalizedDescriptionKey: "标题为空"])
        }
        return "[\(group.title)]"
    }

    func notify(_ title: String) {
        precondition(title.hasPrefix("[") && !samples().isEmpty)
        notifications.signal()
    }
}

let notifications = DispatchSemaphore(value: 0)
let store = newStore(TitleFormatter(notifications: notifications))!
precondition(store.find(title) == nil && !store.same(nil))
let formatted = try store.put(group)
precondition(formatted == "[\(title)]" && notifications.wait(timeout: .now()) == .success)
let alias = store.find(title)!
precondition(store.same(alias))
let preferences = newPreferences()
preferences.label = title
preferences.limit = 32
store.apply(preferences)
precondition(preferences.limit == 32 && alias.label == title)

let change = Task { try await store.waitForUpdate() }
await awaitBlockedCall()
let refreshed = try await alias.refresh(group)
try await change.value
precondition(refreshed == formatted && notifications.wait(timeout: .now()) == .success)
precondition(store.groups().map(\.title) == [title, title])
do {
    _ = try await store.refresh(Group(title: "", items: []))
    fatalError("ignored callback error")
} catch let error as CatalogError {
    precondition(error.message == "标题为空")
}
try await verifyCancellation(store.waitForUpdate)

struct FirstSelection: Selection {
    let store: Store

    func select(_ titles: TitleIteratorRef?) -> Store? {
        guard let titles, titles.hasNext() else { return nil }
        return store.find(titles.next())
    }

    func formatter() -> (any Catalog.Formatter)? {
        TitleFormatter(notifications: DispatchSemaphore(value: 0))
    }
}

let selected = try choose(FirstSelection(store: store), store)
precondition(selected == formatted)
