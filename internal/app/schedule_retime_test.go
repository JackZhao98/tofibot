package app

import "testing"

func TestRetimeText(t *testing.T) {
	for _, c := range []struct{ in, old, new, want string }{
		{"每天早上 6:00（太平洋时间）搜集热门话题", "06:00", "19:14", "每天晚上 7:14（太平洋时间）搜集热门话题"},
		{"6:00-7:00 的会议纪要，每天 6:00 发", "06:00", "07:30", "6:00-7:00 的会议纪要，每天 7:30 发"},
		{"6:00 到 9:00 之间", "06:00", "07:30", "6:00 到 9:00 之间"},
		{"代号 116:00", "16:00", "07:30", "代号 116:00"},
		{"Every day at 6:00 AM Pacific time, research", "06:00", "19:14", "Every day at 7:14 PM Pacific time, research"},
		{"每天 06:00 运行", "06:00", "07:30", "每天 7:30 运行"},
		{"每天 7:00 和 6:00 各看一次", "06:00", "08:00", "每天 7:00 和 8:00 各看一次"},
		{"no time here", "06:00", "08:00", "no time here"},
		{"下午 3:00 开会", "15:00", "16:30", "下午 4:30 开会"},
		{"每天 6:00 am", "06:00", "18:00", "每天 6:00 pm"},
	} {
		if got := retimeText(c.in, c.old, c.new); got != c.want {
			t.Errorf("retimeText(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
