import { createRoot } from "react-dom/client";
import { useState } from "react";
import { Activity, ArrowDownToLine, ArrowUpRight, BarChart3, CalendarDays, CreditCard, Globe, LayoutDashboard, ShoppingBag, Users } from "lucide-react";

import { Badge } from "./ui/badge";
import { Button } from "./ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "./ui/card";

const orders = [
  ["FW-1042", "Maya Chen", "Canvas Weekender", "Dec 4, 2026", "$164.00", "Paid"],
  ["FW-1041", "Sofia Patel", "Trail Daypack", "Dec 4, 2026", "$98.00", "Paid"],
  ["FW-1040", "Eli Park", "Studio Tote", "Dec 3, 2026", "$54.00", "Pending"],
  ["FW-1039", "Amara Okafor", "Canvas Weekender", "Dec 3, 2026", "$164.00", "Paid"],
  ["FW-1038", "Lucas Meyer", "Field Pouch", "Dec 2, 2026", "$36.00", "Refunded"],
];

const periods = {
  "7 days": {
    dates: ["Nov 29", "Nov 30", "Dec 1", "Dec 2", "Dec 3", "Dec 4", "Dec 5"],
    revenue: "$12,840", orders: "198", customers: "144", conversion: "3.9%",
    values: [30, 43, 40, 65, 55, 73, 93],
  },
  "30 days": {
    dates: ["Nov 6", "Nov 11", "Nov 16", "Nov 21", "Nov 26", "Dec 1", "Dec 5"],
    revenue: "$48,560", orders: "762", customers: "518", conversion: "3.6%",
    values: [25, 36, 30, 48, 38, 57, 44, 59, 54, 72, 62, 81, 69, 92],
  },
};

const metrics = [
  ["Revenue", "revenue", "+14.2%", CreditCard],
  ["Orders", "orders", "+8.6%", ShoppingBag],
  ["Customers", "customers", "+12.1%", Users],
  ["Conversion", "conversion", "+0.4 pp", Activity],
];

const channels = [
  ["Direct", 44, "var(--primary)"],
  ["Organic search", 29, "#6c9a87"],
  ["Social", 17, "#a9c5b8"],
  ["Referral", 10, "#cfded6"],
];

function RevenueChart({ period }) {
  return <Card className="revenue">
    <CardHeader>
      <CardTitle>Revenue over time</CardTitle>
      <CardDescription>Gross sales across all channels</CardDescription>
    </CardHeader>
    <CardContent>
      <div className="chart" role="img" aria-label="Bar chart showing an upward revenue trend">
        <div className="chart-axis"><span>$10k</span><span>$7.5k</span><span>$5k</span><span>$2.5k</span><span>$0</span></div>
        <div className="chart-main">
          <div className="bars">{period.values.map((value, index) => <div key={index} style={{ height: value + "%" }} />)}</div>
          <div className="chart-dates">{period.dates.map(date => <span key={date}>{date}</span>)}</div>
        </div>
      </div>
    </CardContent>
  </Card>;
}

function ChannelCard() {
  return <Card>
    <CardHeader><CardTitle>Sales channels</CardTitle><CardDescription>Share of gross revenue</CardDescription></CardHeader>
    <CardContent>
      <div className="channel-stack" aria-hidden="true">{channels.map(([label, share, color]) =>
        <div key={label} style={{ width: share + "%", backgroundColor: color }} />)}</div>
      <ul className="channel-list">{channels.map(([label, share, color]) =>
        <li key={label}><i style={{ backgroundColor: color }} /><span>{label}</span><strong>{share}%</strong></li>)}</ul>
    </CardContent>
  </Card>;
}

function OrderTable() {
  const [status, setStatus] = useState("All statuses");
  const visible = status === "All statuses" ? orders : orders.filter(order => order[5] === status);
  return <Card className="orders">
    <CardHeader className="orders-header">
      <div><CardTitle>Recent orders</CardTitle><CardDescription>Latest purchases from your storefront</CardDescription></div>
      <label className="filter"><span className="sr-only">Order status</span><select value={status} onChange={event => setStatus(event.target.value)}>
        {["All statuses", "Paid", "Pending", "Refunded"].map(value => <option key={value}>{value}</option>)}
      </select></label>
    </CardHeader>
    <CardContent className="table-content">
      <table>
        <thead><tr>{["Order", "Customer", "Product", "Date", "Total", "Status"].map(label => <th key={label} scope="col">{label}</th>)}</tr></thead>
        <tbody>{visible.map(([id, customer, product, date, total, state]) => <tr key={id}>
          <th scope="row">#{id}</th><td>{customer}</td><td>{product}</td><td>{date}</td><td>{total}</td>
          <td><Badge variant="secondary" className={state.toLowerCase()}>{state}</Badge></td>
        </tr>)}</tbody>
      </table>
    </CardContent>
  </Card>;
}

function App() {
  const [range, setRange] = useState("30 days");
  const [view, setView] = useState("Overview");
  const period = periods[range];
  const navigation = [["Overview", LayoutDashboard], ["Sales", BarChart3], ["Orders", ShoppingBag]];

  function exportOrders() {
    const rows = [["Order", "Customer", "Product", "Date", "Total", "Status"], ...orders];
    const csv = rows.map(row => row.map(value => '"' + value.replaceAll('"', '""') + '"').join(",")).join("\n");
    const url = URL.createObjectURL(new Blob([csv], { type: "text/csv" }));
    const link = document.createElement("a");
    link.href = url;
    link.download = "fieldwork-orders.csv";
    link.click();
    URL.revokeObjectURL(url);
  }

  return <div className="shell">
    <aside className="sidebar">
      <div className="brand"><span><Globe size={20} /></span><div><strong>Fieldwork</strong><small>Commerce analytics</small></div></div>
      <nav aria-label="Analytics">{navigation.map(([label, Icon]) =>
        <Button key={label} variant="ghost" aria-current={view === label ? "page" : undefined} className="nav-button" onClick={() => setView(label)}>
          <Icon size={17} />{label}
        </Button>)}</nav>
      <div className="account"><span className="avatar">JD</span><div><strong>Jamie Davis</strong><small>Store owner</small></div></div>
    </aside>
    <main>
      <header className="topbar"><span>Analytics <b>/</b> {view}</span><span className="store"><span /> Fieldwork Supply</span></header>
      <div className="content">
        <section className="heading">
          <div><h1>{view === "Overview" ? "Store overview" : view}</h1><p>Track how your storefront is performing.</p></div>
          <div className="actions">
            <label className="filter range"><CalendarDays size={16} /><span className="sr-only">Date range</span>
              <select value={range} onChange={event => setRange(event.target.value)}>{Object.keys(periods).map(value => <option key={value}>{value}</option>)}</select>
            </label>
            <Button onClick={exportOrders}><ArrowDownToLine size={16} /> Export CSV</Button>
          </div>
        </section>
        {view !== "Orders" && <>
          <section className="metrics" aria-label="Sales metrics">{metrics.map(([label, key, change, Icon]) => <Card key={key}>
            <CardHeader className="metric-header"><CardDescription>{label}</CardDescription><Icon size={17} /></CardHeader>
            <CardContent><div className="metric-number">{period[key]}</div><div className="metric-trend"><ArrowUpRight size={14} /> {change} <span>vs prior period</span></div></CardContent>
          </Card>)}</section>
          <section className="charts" aria-label="Sales charts"><RevenueChart period={period} /><ChannelCard /></section>
        </>}
        {view !== "Sales" && <OrderTable />}
      </div>
    </main>
  </div>;
}

createRoot(document.getElementById("root")).render(<App />);
