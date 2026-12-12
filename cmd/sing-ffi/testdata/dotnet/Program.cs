using Catalog;

var sample = Api.Samples().Single();
if (sample.Key is not [0, 65535] || sample.Count != 7 || sample.Data is not [0, 128, 255])
    throw new Exception("Invalid sample");

Group[] groups = [new("你好\0🦊", [sample])];
var updated = Api.Update(groups, -9);
if (updated is not [{ Title: "你好\0🦊", Items: [{ Count: -2 }] }, { Title: "空", Items: [] }])
    throw new Exception("Invalid update");

try
{
    Api.Update([new("bad", [sample with { Key = [1] }])], 0);
    throw new Exception("Expected a fixed-length array error");
}
catch (ArgumentException) { }

var fetches = await Task.WhenAll(Enumerable.Range(0, 32).Select(i => Api.FetchAsync(groups, i)));
for (int i = 0; i < fetches.Length; i++)
    if (fetches[i][0].Items[0].Count != 7 + i || fetches[i][0].Title != groups[0].Title)
        throw new Exception("Invalid async result");

try
{
    await Api.FetchAsync([], 0);
    throw new Exception("Expected a Go error");
}
catch (GoException e) when (e.Message == "missing groups") { }

using var context = new GoContext();
Api.Check(context);
context.Cancel();
try
{
    Api.Check(context);
    throw new Exception("Expected context cancellation");
}
catch (OperationCanceledException) { }

using var source = new CancellationTokenSource();
var waiting = Api.WaitAsync(source.Token);
if (!SpinWait.SpinUntil(Api.Waiting, TimeSpan.FromSeconds(5)))
    throw new Exception("Go never started waiting");
source.Cancel();
try
{
    await waiting.WaitAsync(TimeSpan.FromSeconds(5));
    throw new Exception("Expected task cancellation");
}
catch (OperationCanceledException e) when (e.CancellationToken == source.Token) { }
if (Api.Waiting() || !waiting.IsCanceled || !Api.WaitAsync(source.Token).IsCanceled)
    throw new Exception("Cancellation did not propagate");

var formatter = new Formatter();
using var store = Api.NewStore(formatter) ?? throw new Exception("Expected a store");
using var prefs = Api.NewPreferences();
prefs.Label = "最近";
prefs.Limit = 20;
store.Apply(prefs);
if (store.Label != "最近" || prefs.Limit != 20)
    throw new Exception("Invalid property values");
var title = store.Put(groups[0]);
if (title != "你好\0🦊:7" || formatter.LastTitle != title || store.Groups().Length != 1)
    throw new Exception("Invalid callback result");

using var alias = store.Find(groups[0].Title) ?? throw new Exception("Missing group");
if (!store.Same(alias) || store.Same(null) || store.Find("absent") != null)
    throw new Exception("Invalid object identity");

try
{
    await alias.RefreshAsync(new("invalid", []));
    throw new Exception("Expected a callback error");
}
catch (GoException e) when (e.Message == "empty group") { }

using var stop = new CancellationTokenSource();
var pending = store.WaitForUpdateAsync(stop.Token);
if (!SpinWait.SpinUntil(Api.Waiting, TimeSpan.FromSeconds(5)))
    throw new Exception("Store never started waiting");
store.Dispose();
stop.Cancel();
try
{
    await pending.WaitAsync(TimeSpan.FromSeconds(5));
    throw new Exception("Expected method cancellation");
}
catch (OperationCanceledException e) when (e.CancellationToken == stop.Token) { }

try
{
    store.Groups();
    throw new Exception("Disposed object is still usable");
}
catch (ObjectDisposedException) { }

if (Api.Choose(new Selection(alias, formatter), alias) != title)
    throw new Exception("Invalid callback references");

if (await alias.RefreshAsync(new("another", [sample])) != "another:7" ||
    formatter.LastTitle != "another:7" || alias.Groups().Length != 2)
    throw new Exception("Lost the shared store or callback");

sealed class Formatter : IFormatter
{
    public string? LastTitle { get; private set; }

    public string Format(Group group)
    {
        if (group.Items.Length == 0) throw new ArgumentException("empty group");
        return $"{group.Title}:{group.Items.Single().Count}";
    }

    public void Notify(string title) => LastTitle = title;
}

sealed class Selection(Store store, IFormatter formatter) : ISelection
{
    public Store? Select(TitleIteratorRef? titles)
    {
        using (titles)
            return titles?.HasNext() == true && titles.Next() == store.Groups()[0].Title ? store : null;
    }

    public IFormatter Formatter() => formatter;
}
