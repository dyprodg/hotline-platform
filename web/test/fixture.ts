// A snapshot the way wallboard-api encodes it.
const totals = (values: object = {}) => ({
  offered: 0,
  answered: 0,
  abandoned: 0,
  handled: 0,
  transfers: 0,
  serviceLevel: 0,
  abandonRate: 0,
  asaMs: "0",
  ahtMs: "0",
  ...values,
});

export const snapshotJson = (waiting = 3) =>
  JSON.stringify({
    asOf: "2026-01-05T09:30:00.5Z",
    events: "12345",
    queues: [
      {
        queueId: "q-billing",
        waiting,
        longestWaitMs: "95000",
        today: totals({ offered: 1200, answered: 90, abandoned: 10, handled: 80, serviceLevel: 0.85, abandonRate: 0.1, asaMs: "11000", ahtMs: "379000" }),
        interval: totals({ offered: 7, answered: 5, abandoned: 1, serviceLevel: 0.5 }),
      },
      { queueId: "q-sales", waiting: 0, longestWaitMs: "0", today: totals(), interval: totals({ offered: 2, answered: 2, serviceLevel: 1 }) },
    ],
    agents: { loggedIn: 20, idle: 4, interacting: 12, offQueue: 1, onBreak: 1, meal: 2, occupancyToday: 0.61 },
    today: {
      allQueues: totals({ offered: 1200, answered: 90, abandoned: 10, handled: 80, serviceLevel: 0.85, abandonRate: 0.1, asaMs: "11000", ahtMs: "379000" }),
      contactsClosed: 95,
      firstContactResolution: 0.77,
      csatAverage: 4.01,
    },
  });
