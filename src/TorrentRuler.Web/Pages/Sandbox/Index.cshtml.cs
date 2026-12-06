using System.Diagnostics;
using Microsoft.AspNetCore.Mvc;
using Microsoft.AspNetCore.Mvc.RazorPages;
using TorrentRuler.Engine;
using TorrentRuler.Engine.Conditions;
using TorrentRuler.Engine.Conditions.AdvancedSql;

namespace TorrentRuler.Web.Pages.Sandbox;

public class IndexModel(IRuleRunner ruleRunner) : PageModel
{
    public const int MaxRows = 1000;
    private static readonly TimeSpan Timeout = TimeSpan.FromSeconds(15);

    [BindProperty]
    public string Sql { get; set; } = "SELECT * FROM qbittorrent LIMIT 20";

    public List<TableInfo> Tables { get; private set; } = [];

    /// <summary>The snapshot's user-defined SQL functions -- the same list the rule editor's Helpers tab shows.</summary>
    public IReadOnlyList<(string Signature, string Description)> Helpers => SourceFieldCatalog.Helpers;
    public List<string> Columns { get; private set; } = [];
    public List<object?[]> Rows { get; private set; } = [];
    public bool Truncated { get; private set; }
    public string? Error { get; private set; }
    public long ElapsedMs { get; private set; }
    public bool Ran { get; private set; }
    public bool TablesDeferred { get; private set; }

    public record ColumnInfo(string Name, string Type);
    public record TableInfo(string Name, int RowCount, List<ColumnInfo> Columns);

    /// <param name="sql">From the rule editor's "Test in SQL sandbox": load this query (without running it).</param>
    public async Task OnGetAsync(string? sql, CancellationToken ct)
    {
        if (!string.IsNullOrWhiteSpace(sql))
        {
            Sql = sql;
        }
        // Building the snapshot refreshes every source over the network, so a plain page
        // load must not do it; the tables list fills in when a query is run.
        TablesDeferred = true;
    }

    public async Task OnPostAsync(CancellationToken ct) => await RunAsync(execute: true, ct);

    private async Task RunAsync(bool execute, CancellationToken ct)
    {
        try
        {
            using var snapshot = await ruleRunner.BuildSandboxSnapshotAsync(ct);
            using var conn = snapshot.OpenReadOnlyConnection();

            var names = new List<string>();
            using (var list = conn.CreateCommand())
            {
                list.CommandText = "SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name";
                using var r = list.ExecuteReader();
                while (r.Read())
                {
                    names.Add(r.GetString(0));
                }
            }

            foreach (var name in names)
            {
                var colNames = new List<ColumnInfo>();
                using (var cols = conn.CreateCommand())
                {
                    cols.CommandText = $"SELECT name, type FROM pragma_table_info('{name.Replace("'", "''")}')";
                    using var r = cols.ExecuteReader();
                    while (r.Read())
                    {
                        colNames.Add(new ColumnInfo(r.GetString(0), r.GetString(1)));
                    }
                }

                using var count = conn.CreateCommand();
                count.CommandText = $"SELECT COUNT(*) FROM \"{name}\"";
                Tables.Add(new TableInfo(name, Convert.ToInt32(count.ExecuteScalar()), colNames));
            }

            if (!execute)
            {
                return;
            }

            Ran = true;
            var sql = (Sql ?? "").Trim().TrimEnd(';');
            if (SqlGuard.Check(sql, allowExplain: true) is { } shapeError)
            {
                Error = shapeError;
                return;
            }

            using var cts = CancellationTokenSource.CreateLinkedTokenSource(ct);
            cts.CancelAfter(Timeout);
            var sw = Stopwatch.StartNew();

            using var command = conn.CreateCommand();
            command.CommandText = sql;
            using var reader = await command.ExecuteReaderAsync(cts.Token);
            for (var i = 0; i < reader.FieldCount; i++)
            {
                Columns.Add(reader.GetName(i));
            }

            while (await reader.ReadAsync(cts.Token))
            {
                if (Rows.Count >= MaxRows)
                {
                    Truncated = true;
                    break;
                }

                var row = new object?[reader.FieldCount];
                for (var i = 0; i < row.Length; i++)
                {
                    row[i] = reader.IsDBNull(i) ? null : reader.GetValue(i);
                }
                Rows.Add(row);
            }

            ElapsedMs = sw.ElapsedMilliseconds;
        }
        catch (OperationCanceledException) when (!ct.IsCancellationRequested)
        {
            Error = $"Query timed out after {Timeout.TotalSeconds:0} seconds.";
        }
        catch (Exception ex)
        {
            Error = ex.Message;
        }
    }
}
